// Generates testdata/vectors/v1/request_from_browser.json: envelopes the
// browser suite 2 implementation (web/src/lib/crypto/suite2.ts) sealed and
// the Go test suite (internal/suite2/vectors_test.go) opens afterwards.
//
// This file is committed. Regenerate it after a change to the TS side with:
//
//	cd web && bun scripts/gen-request-from-browser.ts
//
// The X-Wing encapsulation and the AES-GCM nonce of seal are randomized, so
// every regeneration writes fresh envelope bytes; the Go test only checks
// that Open returns the vector's plaintext, never that the envelope matches
// any fixed capture. That proves TS → Go the same way request.json proves
// Go → TS (the protocol spec §7).

import * as fs from 'node:fs'
import * as path from 'node:path'

import { marshal, type Payload } from '../src/lib/crypto/payload'
import { deriveKeys, open, seal } from '../src/lib/crypto/suite2'

function bytesToHex(bytes: Uint8Array): string {
	return Array.from(bytes)
		.map((b) => b.toString(16).padStart(2, '0'))
		.join('')
}

/** Same deterministic byte style as the Go generator (internal/suite2). */
function fixedScalar(n: number, pattern: number): Uint8Array {
	const out = new Uint8Array(n)
	for (let i = 0; i < n; i++) {
		out[i] = (pattern + i) & 0xff
	}
	return out
}

// Text exactly as the browser would enter it, marshalled by the shared
// payload code (§3.4). Two cases with two M / request id pairs.
const cases: Array<{
	name: string
	m: Uint8Array
	requestId: Uint8Array
	payload: Payload
}> = [
	{
		name: 'text',
		m: fixedScalar(32, 0x10),
		requestId: fixedScalar(16, 0xa0),
		payload: { kind: 'text', text: 'hello sealbox suite 2' },
	},
	{
		name: 'text_64kib',
		m: fixedScalar(32, 0x30),
		requestId: fixedScalar(16, 0xc0),
		payload: { kind: 'text', text: 'a'.repeat(64 * 1024) },
	},
]

const out: Array<{
	name: string
	m: string
	request_id: string
	plaintext: string
	envelope: string
}> = []
for (const c of cases) {
	const keys = await deriveKeys(c.m, c.requestId)
	const plaintext = marshal(c.payload)
	const envelope = await seal(keys.pk, keys.r, c.requestId, plaintext)
	// Open it back before writing, so the vector ships with a passing check.
	const opened = await open(c.m, c.requestId, envelope)
	if (bytesToHex(opened) !== bytesToHex(plaintext)) {
		throw new Error(`self-check failed for ${c.name}`)
	}
	out.push({
		name: c.name,
		m: bytesToHex(c.m),
		request_id: bytesToHex(c.requestId),
		plaintext: bytesToHex(plaintext),
		envelope: bytesToHex(envelope),
	})
}

const target = path.resolve(
	import.meta.dirname ?? __dirname,
	'../../testdata/vectors/v1/request_from_browser.json',
)
fs.writeFileSync(target, `${JSON.stringify(out, null, 2)}\n`, 'utf-8')
console.log(`wrote ${target} (${out.map((c) => c.name).join(', ')})`)
