/**
 * Vector and property tests for suite 2 (request-a-secret) crypto.
 *
 * Loads shared test vectors from testdata/vectors/v1/ and checks that the
 * TypeScript implementation is byte-compatible with the Go reference. The
 * requester side (everything derived from M) is fully deterministic, so
 * every derived value and both fragments are compared hex by hex. Because
 * the X-Wing encapsulation of seal is randomized, the vector envelope is
 * only opened, never re-sealed (§7); the seal side is covered by properties
 * and by the committed request_from_browser.json vector that Go opens.
 */

import * as fs from 'node:fs'
import * as os from 'node:os'
import * as path from 'node:path'
import * as fc from 'fast-check'
import { describe, expect, it } from 'vite-plus/test'

import { encode as b64uEncode } from './b64u'
import { marshal, unmarshal } from './payload'
import {
	checkKey,
	deriveKeys,
	ErrInvalidEnvelope,
	ErrInvalidFragment,
	ErrInvalidKey,
	ErrInvalidLength,
	fileKey,
	HPK_SIZE,
	ID_SIZE,
	KEY_SIZE,
	open,
	parsePrivateFragment,
	parsePublicFragment,
	privateFragment,
	publicFragment,
	seal,
} from './suite2'

// ── Vector loaders ──────────────────────────────────────────────────────────

const VEC_DIR = path.resolve(
	import.meta.dirname ?? __dirname,
	'../../../../testdata/vectors/v1',
)

/** One request.json case, hex everywhere, unpadded (mirrors RequestVectorCase). */
interface RequestCase {
	name: string
	m: string
	request_id: string
	r: string
	seed: string
	pk: string
	hpk: string
	read_token: string
	respond_token: string
	public_fragment: string
	private_fragment: string
	plaintext: string
	envelope: string
}

/** One request_invalid.json case (mirrors RequestInvalidCase). */
interface RequestInvalidCase {
	name: string
	m: string
	request_id: string
	envelope: string
	expect: 'auth'
}

/** One request_from_browser.json case: plain fields, hex (mirrors the Go check). */
interface RequestFromBrowserCase {
	name: string
	m: string
	request_id: string
	plaintext: string
	envelope: string
}

function loadJSON<T>(file: string): T[] {
	const raw = fs.readFileSync(path.join(VEC_DIR, file), 'utf-8')
	return JSON.parse(raw) as T[]
}

function hexToBytes(hex: string): Uint8Array {
	const bytes = new Uint8Array(hex.length / 2)
	for (let i = 0; i < hex.length; i += 2) {
		bytes[i / 2] = Number.parseInt(hex.slice(i, i + 2), 16)
	}
	return bytes
}

function bytesToHex(bytes: Uint8Array): string {
	return Array.from(bytes)
		.map((b) => b.toString(16).padStart(2, '0'))
		.join('')
}

/** Deterministic byte string of length n filled with (pattern + i). */
function fixedScalar(n: number, pattern: number): Uint8Array {
	const out = new Uint8Array(n)
	for (let i = 0; i < n; i++) {
		out[i] = (pattern + i) & 0xff
	}
	return out
}

// ── Valid vector cases (Go → TS) ────────────────────────────────────────────

async function runValidCase(c: RequestCase): Promise<void> {
	const m = hexToBytes(c.m)
	const requestId = hexToBytes(c.request_id)

	// Every derived value must match the vector (§4.2).
	const keys = await deriveKeys(m, requestId)
	expect(bytesToHex(keys.r)).toBe(c.r)
	expect(bytesToHex(keys.seed)).toBe(c.seed)
	expect(bytesToHex(keys.pk)).toBe(c.pk)
	expect(bytesToHex(keys.hpk)).toBe(c.hpk)
	expect(bytesToHex(keys.readToken)).toBe(c.read_token)
	expect(bytesToHex(keys.respondToken)).toBe(c.respond_token)
	expect(keys.pk.length).toBe(1216)
	expect(keys.hpk.length).toBe(HPK_SIZE)

	// Fragments must round trip (§4.2).
	expect(publicFragment(keys.hpk, keys.r)).toBe(c.public_fragment)
	expect(privateFragment(m)).toBe(c.private_fragment)
	const pub = parsePublicFragment(c.public_fragment)
	expect(bytesToHex(pub.hpk)).toBe(c.hpk)
	expect(bytesToHex(pub.r)).toBe(c.r)
	expect(bytesToHex(parsePrivateFragment(c.private_fragment))).toBe(c.m)

	// checkKey accepts the matching pair (§4.2).
	await checkKey(keys.pk, keys.hpk)

	// Open the captured envelope with the vector inputs (§4.3).
	const plaintext = hexToBytes(c.plaintext)
	const opened = await open(m, requestId, hexToBytes(c.envelope))
	expect(bytesToHex(opened)).toBe(bytesToHex(plaintext))
	// The payload must be valid suite JSON (§3.4): marshal(unmarshal(x)) is
	// the identity, the same check the suite 1 vectors run.
	expect(bytesToHex(marshal(unmarshal(opened)))).toBe(bytesToHex(opened))
}

// ── Tests ───────────────────────────────────────────────────────────────────

describe('suite 2 (request) crypto', () => {
	it('passes all valid vectors from request.json', async () => {
		const cases = loadJSON<RequestCase>('request.json')
		expect(cases.length).toBeGreaterThan(0)
		for (const c of cases) {
			await runValidCase(c)
		}
	})

	it('rejects all invalid vectors from request_invalid.json with the same error', async () => {
		const cases = loadJSON<RequestInvalidCase>('request_invalid.json')
		expect(cases.length).toBeGreaterThan(0)
		for (const c of cases) {
			expect(c.expect).toBe('auth')
			await expect(
				open(hexToBytes(c.m), hexToBytes(c.request_id), hexToBytes(c.envelope)),
			).rejects.toThrow(ErrInvalidEnvelope)
		}
	})

	it('rejects wrong input sizes before any crypto work', async () => {
		const m = fixedScalar(KEY_SIZE, 0x90)
		const requestId = fixedScalar(ID_SIZE, 0xd4)
		await expect(
			deriveKeys(new Uint8Array(KEY_SIZE - 1), requestId),
		).rejects.toThrow(ErrInvalidLength)
		await expect(deriveKeys(m, new Uint8Array(ID_SIZE + 1))).rejects.toThrow(
			ErrInvalidLength,
		)
	})

	it('writes a browser-sealed envelope to a temp file and opens it back', async () => {
		// Simulates the persistence path: the browser seals, the bytes travel
		// through a JSON file, then any reader opens them again. Temp location
		// only, inside the test run, never committed.
		const m = fixedScalar(KEY_SIZE, 0x50)
		const requestId = fixedScalar(ID_SIZE, 0xe0)
		const keys = await deriveKeys(m, requestId)
		const plaintext = marshal({ kind: 'text', text: 'browser sealed suite 2' })
		const envelope = await seal(keys.pk, keys.r, requestId, plaintext)

		const dir = path.join(
			os.tmpdir(),
			`sealbox-suite2-${Date.now()}-${process.pid}`,
		)
		fs.mkdirSync(dir, { recursive: true })
		const file = path.join(dir, 'envelope.json')
		fs.writeFileSync(
			file,
			JSON.stringify({
				name: 'browser_round_trip',
				m: bytesToHex(m),
				request_id: bytesToHex(requestId),
				plaintext: bytesToHex(plaintext),
				envelope: bytesToHex(envelope),
			}),
			'utf-8',
		)

		// Read it back as any other reader would and open.
		const stored = JSON.parse(
			fs.readFileSync(file, 'utf-8'),
		) as RequestFromBrowserCase
		const opened = await open(
			hexToBytes(stored.m),
			hexToBytes(stored.request_id),
			hexToBytes(stored.envelope),
		)
		expect(bytesToHex(opened)).toBe(bytesToHex(plaintext))
	})

	it('seals and opens payloads up to 64 KiB (property)', async () => {
		const m = fixedScalar(KEY_SIZE, 0x60)
		const requestId = fixedScalar(ID_SIZE, 0xd0)
		const keys = await deriveKeys(m, requestId)
		// The payload format is the suite 1 payload (§3.4); the envelope
		// carries the marshalled bytes, but the property is over arbitrary
		// payloads exactly like Go's rapid.Check (§4.3).
		await fc.assert(
			fc.asyncProperty(
				fc.uint8Array({ minLength: 0, maxLength: 64 * 1024 }),
				async (payload) => {
					const env = await seal(keys.pk, keys.r, requestId, payload)
					const out = await open(m, requestId, env)
					expect(bytesToHex(out)).toBe(bytesToHex(payload))
				},
			),
			{ numRuns: 12 },
		)
	})

	it('fails open with the same error for any flipped bit (property)', async () => {
		const m = fixedScalar(KEY_SIZE, 0x70)
		const requestId = fixedScalar(ID_SIZE, 0xd1)
		const keys = await deriveKeys(m, requestId)
		const payload = marshal({ kind: 'text', text: 'bit flip target' })
		const env = await seal(keys.pk, keys.r, requestId, payload)
		await fc.assert(
			fc.asyncProperty(
				fc.integer({ min: 0, max: env.length - 1 }),
				fc.integer({ min: 0, max: 7 }),
				async (byteIdx, bitIdx) => {
					const mutated = new Uint8Array(env)
					const current = mutated[byteIdx]
					if (current === undefined) {
						throw new Error('index out of range')
					}
					mutated[byteIdx] = current ^ (1 << bitIdx)
					await expect(open(m, requestId, mutated)).rejects.toThrow(
						ErrInvalidEnvelope,
					)
				},
			),
			{ numRuns: 64 },
		)
	})

	it('fails open with a wrong M or a wrong request id', async () => {
		const m = fixedScalar(KEY_SIZE, 0x80)
		const requestId = fixedScalar(ID_SIZE, 0xd2)
		const keys = await deriveKeys(m, requestId)
		const payload = marshal({ kind: 'text', text: 'wrong opener' })
		const env = await seal(keys.pk, keys.r, requestId, payload)
		// Envelope intact, wrong opener: every failure is ErrInvalidEnvelope (§4.3).
		await expect(
			open(fixedScalar(KEY_SIZE, 0x81), requestId, env),
		).rejects.toThrow(ErrInvalidEnvelope)
		await expect(open(m, fixedScalar(ID_SIZE, 0xd3), env)).rejects.toThrow(
			ErrInvalidEnvelope,
		)
	})

	it('accepts exactly the (pk, H(pk)) pair with checkKey', async () => {
		// Mirrors keys_validkey_test.go: the matching pair is accepted, any
		// flip on either side is rejected with the same ErrInvalidKey.
		const m = fixedScalar(KEY_SIZE, 0x20)
		const requestId = fixedScalar(ID_SIZE, 0xa2)
		const keys = await deriveKeys(m, requestId)
		await checkKey(keys.pk, keys.hpk)
		const flippedPK = new Uint8Array(keys.pk)
		const firstPK = flippedPK[0]
		if (firstPK === undefined) {
			throw new Error('pk is empty')
		}
		flippedPK[0] = firstPK ^ 0x01
		await expect(checkKey(flippedPK, keys.hpk)).rejects.toThrow(ErrInvalidKey)
		const flippedHPK = new Uint8Array(keys.hpk)
		const firstHPK = flippedHPK[0]
		if (firstHPK === undefined) {
			throw new Error('hpk is empty')
		}
		flippedHPK[0] = firstHPK ^ 0x01
		await expect(checkKey(keys.pk, flippedHPK)).rejects.toThrow(ErrInvalidKey)
		await expect(checkKey(keys.pk.slice(0, 1215), keys.hpk)).rejects.toThrow(
			ErrInvalidKey,
		)
		await expect(checkKey(keys.pk, keys.hpk.slice(0, 31))).rejects.toThrow(
			ErrInvalidKey,
		)
	})

	it('derives file keys without the server key share (§4.3)', async () => {
		// Same shape as suite 1's fileKey but root alone instead of root || srv,
		// and the raw file id bytes concatenated after the label, never decoded
		// as text.
		const m = fixedScalar(KEY_SIZE, 0x30)
		const requestId = fixedScalar(ID_SIZE, 0xa3)
		const keys = await deriveKeys(m, requestId)
		const fileNonce = fixedScalar(ID_SIZE, 0x40)
		const fileId = fixedScalar(ID_SIZE, 0x41)
		const fk = await fileKey(keys.r, fileNonce, fileId)
		const again = await fileKey(keys.r, fileNonce, fileId)
		expect(bytesToHex(fk)).toBe(bytesToHex(again))
		expect(fk.length).toBe(KEY_SIZE)
		// Different file id or nonce → different key; a flipped nonce byte is
		// a different salt.
		const otherId = fixedScalar(ID_SIZE, 0x42)
		const fkOtherId = await fileKey(keys.r, fileNonce, otherId)
		expect(bytesToHex(fk)).not.toBe(bytesToHex(fkOtherId))
		const otherNonce = new Uint8Array(fileNonce)
		const firstNonce = otherNonce[0]
		if (firstNonce === undefined) {
			throw new Error('nonce is empty')
		}
		otherNonce[0] = firstNonce ^ 0x01
		const fkOtherNonce = await fileKey(keys.r, otherNonce, fileId)
		expect(bytesToHex(fk)).not.toBe(bytesToHex(fkOtherNonce))
	})

	it('rejects malformed public fragments with the same error', async () => {
		const m = fixedScalar(KEY_SIZE, 0x10)
		const requestId = fixedScalar(ID_SIZE, 0xa1)
		const keys = await deriveKeys(m, requestId)
		const hpkB64 = b64uEncode(keys.hpk)
		const rB64 = b64uEncode(keys.r)
		const valid = publicFragment(keys.hpk, keys.r)
		const bad: string[] = [
			'',
			'2',
			`2.${hpkB64}`,
			`${valid}.${hpkB64}`,
			`1.${hpkB64}.${rB64}`,
			`.${hpkB64}.${rB64}`,
			`two.${hpkB64}.${rB64}`,
			`2.${hpkB64}=.${rB64}`,
			`${valid} `,
			` ${valid}`,
			`2.${hpkB64.slice(0, 42)}.${rB64}`,
			// Non-canonical trailing bits: the 43-char encoding of 32 bytes has
			// two unused bits, so a differently padded last char must be rejected.
			`2.${nonCanonical(hpkB64)}.${rB64}`,
		]
		for (const fragment of bad) {
			expect(() => parsePublicFragment(fragment), fragment).toThrow(
				ErrInvalidFragment,
			)
		}
	})

	it('rejects malformed private fragments with the same error', async () => {
		const m = fixedScalar(KEY_SIZE, 0x11)
		const mB64 = b64uEncode(m)
		const bad: string[] = [
			'',
			'2',
			`2.${mB64}.${mB64}`,
			`1.${mB64}`,
			`.${mB64}`,
			`2.${mB64}=`,
			`two.${mB64}`,
			`${mB64}${' '}`,
			`2.${mB64.slice(0, 42)}`,
			`2.${nonCanonical(mB64)}`,
		]
		for (const fragment of bad) {
			expect(() => parsePrivateFragment(fragment), fragment).toThrow(
				ErrInvalidFragment,
			)
		}
	})

	it('rejects fragments with non-b64u characters and wrong lengths', async () => {
		const m = fixedScalar(KEY_SIZE, 0x12)
		const requestId = fixedScalar(ID_SIZE, 0xa3)
		const keys = await deriveKeys(m, requestId)
		const hpkB64 = b64uEncode(keys.hpk)
		const rB64 = b64uEncode(keys.r)
		// '+', '/' and '=' are base64 (RFC 4648 §4) but never base64url (§2).
		for (const ch of ['+', '/', '=', ' ']) {
			expect(() =>
				parsePublicFragment(`2.${ch + hpkB64.slice(1)}.${rB64}`),
			).toThrow(ErrInvalidFragment)
			expect(() => parsePrivateFragment(`2.${ch + hpkB64.slice(1)}`)).toThrow(
				ErrInvalidFragment,
			)
		}
	})
})

// b64u that decodes to the same 32 bytes but does not re-encode to itself:
// 43 chars cover 258 bits for exactly 256 payload bits, so the last character
// has two unused trailing bits and any variant that changes them is
// non-canonical. Mirrors the Go helper in link_test.go.
function nonCanonical(b64: string): string {
	const alphabet =
		'ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_'
	if (b64.length !== 43) {
		throw new Error('b64u field is not 43 chars')
	}
	const last = b64[b64.length - 1]
	if (last === undefined) {
		throw new Error('b64u field is empty')
	}
	const v = alphabet.indexOf(last)
	if (v < 0) {
		throw new Error('b64u field is not b64u')
	}
	let variant = (v & ~0x3) | ((v + 1) & 0x3) // another char with the same significand
	if (variant === v) {
		variant = (v & ~0x3) | ((v + 2) & 0x3)
	}
	if (variant === v) {
		throw new Error('no non-canonical variant found')
	}
	const next = alphabet[variant]
	if (next === undefined) {
		throw new Error('variant out of the alphabet')
	}
	return b64.slice(0, -1) + next
}
