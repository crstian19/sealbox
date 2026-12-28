/**
 * Property and vector tests for suite 1 (text) crypto.
 *
 * Loads shared test vectors from testdata/vectors/v1/ and checks that the
 * TypeScript implementation is byte-compatible with the Go reference.
 * Also exercises fast-check properties for round-trips, tampering and edge
 * cases.
 */

import * as fs from 'node:fs'
import * as path from 'node:path'
import * as fc from 'fast-check'
import { describe, expect, it } from 'vite-plus/test'

import { decode as b64uDecode, encode as b64uEncode } from './b64u'
import {
	aad,
	ErrInvalidEnvelope,
	ErrInvalidKDF,
	NONCE_SIZE,
	open,
	sealWithNonce,
} from './envelope'
import {
	deriveKeys,
	fileKey,
	type KDFDesc,
	kdfDescBytes,
	passwordKey,
	tokenHash,
	validateKDF,
} from './keys'
import { ErrInvalidPadding, pad, paddedLen, unpad } from './padding'
import {
	ErrInvalidPayload,
	ErrUnknownKind,
	marshal,
	type Payload,
	unmarshal,
} from './payload'

// ── Vector loaders ──────────────────────────────────────────────────────────

/** Returns a copy of `data` with one bit of byte `index` flipped. */
function flipBit(data: Uint8Array, index: number, bit: number): Uint8Array {
	const value = data[index]
	if (value === undefined) throw new RangeError(`no byte at index ${index}`)
	const copy = new Uint8Array(data)
	copy[index] = value ^ (1 << bit)
	return copy
}

const VEC_DIR = path.resolve(
	import.meta.dirname ?? __dirname,
	'../../../../testdata/vectors/v1',
)

interface LinkCase {
	name: string
	k: string
	secret_id: string
	password: string | null
	kdf: null | { m_kib: number; t: number; p: number; salt: string }
	srv: string
	nonce: string
	plaintext: string
	lookup_token: string
	pw_key: string | null
	root: string
	read_token: string
	enc_key: string
	read_token_hash: string
	lookup_token_hash: string
	kdf_desc: string
	aad: string
	envelope: string
	file_nonce?: string
	file_id?: string
	file_key?: string
}

interface PadmeCase {
	n: number
	padded_len: number
}

interface LinkInvalidCase {
	name: string
	expect: 'auth' | 'kdf_desc' | 'padding' | 'unknown'
	k: string
	secret_id: string
	password: string | null
	kdf: null | { m_kib: number; t: number; p: number; salt: string }
	srv: string
	nonce: string
	plaintext: string
	lookup_token: string
	pw_key: string | null
	root: string
	read_token: string
	enc_key: string
	read_token_hash: string
	lookup_token_hash: string
	kdf_desc: string
	aad: string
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

// ── Helpers ────────────────────────────────────────────────────────────────

function makeKDFDesc(
	kdf: null | { m_kib: number; t: number; p: number; salt: string },
): KDFDesc {
	if (kdf === null) {
		return {}
	}
	return {
		MemoryKiB: kdf.m_kib,
		Time: kdf.t,
		Threads: kdf.p,
		Salt: hexToBytes(kdf.salt),
	}
}

function makePassword(password: string | null): Uint8Array {
	if (password === null || password.length === 0) {
		return new Uint8Array(0)
	}
	return new TextEncoder().encode(password)
}

async function runValidCase(c: LinkCase): Promise<void> {
	const k = hexToBytes(c.k)
	const secretId = hexToBytes(c.secret_id)
	const password = makePassword(c.password)
	const desc = makeKDFDesc(c.kdf)
	const srv = hexToBytes(c.srv)
	const nonce = hexToBytes(c.nonce)
	const plaintext = new TextEncoder().encode(c.plaintext)

	// Derive keys.
	const keys = await deriveKeys(k, secretId, password, desc)

	// Check lookup_token.
	expect(bytesToHex(keys.lookupToken)).toBe(c.lookup_token)

	// Check root.
	expect(bytesToHex(keys.root)).toBe(c.root)

	// Check read_token.
	expect(bytesToHex(keys.readToken)).toBe(c.read_token)

	// Check enc_key.
	expect(bytesToHex(keys.encKey)).toBe(c.enc_key)

	// Check pw_key (when password is set).
	if (c.pw_key !== null && c.pw_key.length > 0) {
		const pwKey = await passwordKey(password, desc)
		expect(bytesToHex(pwKey)).toBe(c.pw_key)
	}

	// Check kdf_desc_bytes.
	const descBytes = kdfDescBytes(desc)
	expect(bytesToHex(descBytes)).toBe(c.kdf_desc)

	// Check AAD.
	const expectedAAD = hexToBytes(c.aad)
	const actualAAD = await aad(secretId, desc)
	expect(bytesToHex(actualAAD)).toBe(bytesToHex(expectedAAD))

	// Check envelope by sealing with the known nonce.
	const sealed = await sealWithNonce(
		keys.encKey,
		secretId,
		desc,
		plaintext,
		nonce,
	)
	expect(bytesToHex(sealed)).toBe(c.envelope)

	// Open the envelope and check plaintext.
	const opened = await open(keys.encKey, secretId, desc, hexToBytes(c.envelope))
	expect(bytesToHex(opened)).toBe(bytesToHex(plaintext))

	// The payload JSON must be byte-identical to what Go MarshalPayload writes.
	expect(bytesToHex(marshal(unmarshal(plaintext)))).toBe(bytesToHex(plaintext))

	// Check file_key if present.
	if (c.file_key && c.file_nonce && c.file_id) {
		const fileNonce = hexToBytes(c.file_nonce)
		const fileId = hexToBytes(c.file_id)
		const fk = await fileKey(keys.root, srv, fileNonce, fileId)
		expect(bytesToHex(fk)).toBe(c.file_key)
	}

	// Check token hashes.
	if (c.lookup_token_hash) {
		const hash = await tokenHash(hexToBytes(c.lookup_token))
		expect(bytesToHex(hash)).toBe(c.lookup_token_hash)
	}
	if (c.read_token_hash) {
		const hash = await tokenHash(hexToBytes(c.read_token))
		expect(bytesToHex(hash)).toBe(c.read_token_hash)
	}
}

async function runInvalidCase(c: LinkInvalidCase): Promise<void> {
	const k = hexToBytes(c.k)
	const secretId = hexToBytes(c.secret_id)
	const password = makePassword(c.password)
	const desc = makeKDFDesc(c.kdf)
	const envelope = hexToBytes(c.envelope)

	let error: Error | null = null
	let errorKind: 'auth' | 'kdf_desc' | 'padding' | 'unknown' = 'unknown'

	switch (c.expect) {
		case 'kdf_desc': {
			// Use a different KDF desc that fails validation before derivation.
			const wrongDesc: KDFDesc = {
				MemoryKiB: 1024,
				Time: 2,
				Threads: 1,
				Salt: hexToBytes('d3d4d5d6d7d8d9dadbdcdddedfe0e1e2'),
			}
			try {
				await deriveKeys(k, secretId, password, wrongDesc)
			} catch (e) {
				error = e as Error
				errorKind = e instanceof ErrInvalidKDF ? 'kdf_desc' : 'unknown'
			}
			break
		}
		default: {
			// For auth and padding cases, derive keys with the vector's desc.
			const keys = await deriveKeys(k, secretId, password, desc)

			switch (c.expect) {
				case 'auth': {
					// Flip a bit in the ciphertext.
					const tampered = flipBit(envelope, envelope.length - 1, 0)
					try {
						await open(keys.encKey, secretId, desc, tampered)
					} catch (e) {
						error = e as Error
						errorKind = e instanceof ErrInvalidEnvelope ? 'auth' : 'unknown'
					}
					break
				}
				case 'padding': {
					// This case expects padding failure. The vectors have tampered envelopes
					// with bad padding structure.
					try {
						await open(keys.encKey, secretId, desc, envelope)
					} catch (e) {
						error = e as Error
						// Padding errors come from unpad, which throws ErrInvalidPadding
						errorKind = e === ErrInvalidPadding ? 'padding' : 'unknown'
					}
					break
				}
				default:
					error = new Error('unexpected test case')
			}
			break
		}
	}

	expect(error).not.toBeNull()
	expect(errorKind).toBe(c.expect)
}

// ── Tests ───────────────────────────────────────────────────────────────────

describe('suite 1 (text) crypto', () => {
	it('passes all valid vectors from link.json', async () => {
		const cases = loadJSON<LinkCase>('link.json')
		expect(cases.length).toBeGreaterThan(0)
		for (const c of cases) {
			await runValidCase(c)
		}
	})

	it('passes all padme vectors from padme.json', () => {
		const cases = loadJSON<PadmeCase>('padme.json')
		expect(cases.length).toBeGreaterThan(0)
		for (const c of cases) {
			expect(paddedLen(c.n)).toBe(c.padded_len)
		}
	})

	it('rejects all invalid vectors from link_invalid.json', async () => {
		const cases = loadJSON<LinkInvalidCase>('link_invalid.json')
		expect(cases.length).toBeGreaterThan(0)
		for (const c of cases) {
			await runInvalidCase(c)
		}
	})

	it('round-trips text payloads through marshal/unmarshal', async () => {
		await fc.assert(
			fc.property(fc.string(), (text) => {
				const payload: Payload = { kind: 'text', text }
				const bytes = marshal(payload)
				const parsed = unmarshal(bytes)
				expect(parsed.kind).toBe('text')
				expect(parsed.text).toBe(text)
			}),
		)
	})

	it('round-trips files payloads through marshal/unmarshal', async () => {
		await fc.assert(
			fc.property(
				fc.array(
					fc.record({
						id: fc
							.uint8Array({ minLength: 16, maxLength: 16 })
							.map((bytes) => b64uEncode(bytes)),
						name: fc.string({ minLength: 1 }),
						type: fc.string(),
						size: fc.nat(),
					}),
					{ minLength: 1, maxLength: 50 },
				),
				fc.string(),
				(files, text) => {
					// A files payload keeps the text message next to the files.
					const payload: Payload = { kind: 'files', text, files }
					const bytes = marshal(payload)
					const parsed = unmarshal(bytes)
					expect(parsed.kind).toBe('files')
					expect(parsed.text).toBe(text)
					expect(parsed.files).toEqual(files)
				},
			),
		)
	})

	it('marshals a files payload with text byte-identical to Go', () => {
		// Output of Go suite1.MarshalPayload for the same payload: the text
		// message travels with the files, and markup is not escaped.
		const payload: Payload = {
			kind: 'files',
			text: 'hi <x>',
			files: [{ id: 'AAAAAAAAAAAAAAAAAAAAAA', name: 'a', type: '', size: 1 }],
		}
		expect(new TextDecoder().decode(marshal(payload))).toBe(
			'{"kind":"files","text":"hi <x>","files":[{"id":"AAAAAAAAAAAAAAAAAAAAAA","name":"a","type":"","size":1}]}',
		)
	})

	it('rejects unknown payload kinds', async () => {
		await fc.assert(
			fc.property(
				fc.string().filter((s) => s !== 'text' && s !== 'files'),
				(kind) => {
					const payload = { kind } as unknown as Payload
					expect(() => marshal(payload)).toThrow(ErrUnknownKind)
				},
			),
		)
	})

	it('rejects text payloads with files', async () => {
		await fc.assert(
			fc.property(
				fc.array(
					fc.record({
						id: fc
							.uint8Array({ minLength: 16, maxLength: 16 })
							.map((bytes) => b64uEncode(bytes)),
						name: fc.string({ minLength: 1 }),
						type: fc.string(),
						size: fc.nat(),
					}),
					{ minLength: 1 },
				),
				(files) => {
					const payload: Payload = { kind: 'text', files }
					expect(() => marshal(payload)).toThrow(ErrInvalidPayload)
				},
			),
		)
	})

	it('rejects files payloads with 0 files', () => {
		const payload: Payload = { kind: 'files', files: [] }
		expect(() => marshal(payload)).toThrow(ErrInvalidPayload)
	})

	it('rejects files payloads with >50 files', () => {
		const files = Array.from({ length: 51 }, (_, i) => ({
			id: b64uEncode(new Uint8Array(16).fill(i)),
			name: `file${i}`,
			type: 'text/plain',
			size: i,
		}))
		const payload: Payload = { kind: 'files', files }
		expect(() => marshal(payload)).toThrow(ErrInvalidPayload)
	})

	it('unpad is strict: rejects bad padding markers', async () => {
		await fc.assert(
			fc.property(fc.uint8Array({ minLength: 1 }), (bytes) => {
				// Force a non-canonical padding by removing the 0x80 marker.
				const padded = new Uint8Array(bytes.length + 1)
				padded.set(bytes)
				padded[bytes.length] = 0x00 // Wrong marker.
				expect(() => unpad(padded)).toThrow(ErrInvalidPadding)
			}),
		)
	})

	it('paddedLen always returns at least 256', async () => {
		await fc.assert(
			fc.property(fc.nat({ max: 1 << 29 }), (n) => {
				expect(paddedLen(n)).toBeGreaterThanOrEqual(256)
			}),
		)
	})

	it('pad and unpad round-trip for all valid lengths', async () => {
		await fc.assert(
			fc.property(fc.uint8Array({ minLength: 0, maxLength: 1024 }), (data) => {
				const padded = pad(data)
				expect(padded.length).toBe(paddedLen(data.length))
				const unpadded = unpad(padded)
				expect(bytesToHex(unpadded)).toBe(bytesToHex(data))
			}),
		)
	})

	it('b64u round-trips for arbitrary byte arrays', async () => {
		await fc.assert(
			fc.property(fc.uint8Array({ minLength: 0, maxLength: 256 }), (bytes) => {
				const encoded = b64uEncode(bytes)
				const decoded = b64uDecode(encoded)
				expect(bytesToHex(decoded)).toBe(bytesToHex(bytes))
			}),
		)
	})

	it('b64u decode rejects invalid characters', async () => {
		await fc.assert(
			fc.property(
				fc.string().filter((s) => !/^[A-Za-z0-9_-]*$/.test(s)),
				(s) => {
					expect(() => b64uDecode(s)).toThrow()
				},
			),
		)
	})

	it('b64u decode rejects invalid lengths (len % 4 === 1)', async () => {
		await fc.assert(
			fc.property(
				fc
					.array(fc.constantFrom('A', 'B', 'C', 'D', 'E', 'F', 'G'))
					.filter((arr) => arr.length % 4 === 1),
				(arr) => {
					const s = arr.join('')
					expect(() => b64uDecode(s)).toThrow()
				},
			),
		)
	})

	it('validateKDF accepts only valid parameter ranges', async () => {
		await fc.assert(
			fc.property(
				fc.nat({ max: 256 * 1024 }),
				fc.nat({ max: 10 }),
				fc.constantFrom(1),
				fc.uint8Array({ minLength: 16, maxLength: 16 }),
				(m, t, p, salt) => {
					const desc: KDFDesc = {
						MemoryKiB: m,
						Time: t,
						Threads: p,
						Salt: salt,
					}
					const err = validateKDF(desc)
					// m < 19*1024 or t < 2 should fail.
					if (m < 19 * 1024 || t < 2) {
						expect(err).not.toBeNull()
					}
				},
			),
		)
	})

	it('open and seal round-trip for arbitrary plaintexts', async () => {
		const k = hexToBytes(
			'1111111111111111111111111111111111111111111111111111111111111111',
		)
		const secretId = hexToBytes('22222222222222222222222222222222')
		const encKey = await deriveKeys(k, secretId, new Uint8Array(0), {}).then(
			(keys) => keys.encKey,
		)

		await fc.assert(
			fc.property(
				fc.uint8Array({ minLength: 0, maxLength: 512 }),
				async (plaintext) => {
					const desc: KDFDesc = {}
					const sealed = await sealWithNonce(
						encKey,
						secretId,
						desc,
						plaintext,
						new Uint8Array(NONCE_SIZE).fill(0x42),
					)
					const opened = await open(encKey, secretId, desc, sealed)
					expect(bytesToHex(opened)).toBe(bytesToHex(plaintext))
				},
			),
		)
	})

	it('tampered envelopes fail authentication', async () => {
		const k = hexToBytes(
			'1111111111111111111111111111111111111111111111111111111111111111',
		)
		const secretId = hexToBytes('22222222222222222222222222222222')
		const encKey = await deriveKeys(k, secretId, new Uint8Array(0), {}).then(
			(keys) => keys.encKey,
		)
		const plaintext = new TextEncoder().encode('hello world')
		const desc: KDFDesc = {}
		const nonce = new Uint8Array(NONCE_SIZE).fill(0x42)

		const sealed = await sealWithNonce(encKey, secretId, desc, plaintext, nonce)

		// Flip one bit.
		const tampered = flipBit(sealed, sealed.length - 1, 0)

		await expect(open(encKey, secretId, desc, tampered)).rejects.toThrow(
			ErrInvalidEnvelope,
		)
	})
})
