/**
 * STREAM file encryption tests (spec §3.6).
 *
 * Vector tests: every case in testdata/vectors/v1/stream.json, read from the
 * repo file, never copied. Checks blob_sha256, blob_len, blob_first/last and
 * decrypt round-trip back to the plaintext.
 *
 * Properties: decrypt(encrypt(x)) = x at boundary sizes; any single flipped
 * bit fails auth; dropped, reordered, duplicated, truncated chunks fail.
 *
 * Chunk size is 1 MiB in production; tests lower it with setChunkSize to
 * exercise multi-chunk padding cheaply.
 */

import * as fs from 'node:fs'
import * as path from 'node:path'
import * as fc from 'fast-check'
import { afterEach, describe, expect, it } from 'vite-plus/test'

import {
	CHUNK_NONCE_SIZE,
	CHUNK_SIZE,
	chunkNonce,
	chunkOffset,
	decryptFile,
	ErrStreamAuth,
	ErrStreamBadPadding,
	ErrStreamMissingLast,
	ErrStreamTrailingData,
	encryptFile,
	FILE_NONCE_SIZE,
	setChunkSize,
	TAG_SIZE,
} from './stream'

/** Returns a copy of `data` with one bit of byte `index` flipped. */
function flipBit(data: Uint8Array, index: number, bit: number): Uint8Array {
	const value = data[index]
	if (value === undefined) throw new RangeError(`no byte at index ${index}`)
	const copy = new Uint8Array(data)
	copy[index] = value ^ (1 << bit)
	return copy
}

/** Deterministic pseudo-random fill for test data (avoids getRandomValues 64 KiB cap). */
function fillPseudoRandom(b: Uint8Array): void {
	let x = 0x9e3779b9
	for (let i = 0; i < b.length; i++) {
		x = (Math.imul(x, 1664525) + 1013904223) >>> 0
		b[i] = x & 0xff
	}
}

// ── Vector helpers ──────────────────────────────────────────────────────────

const VEC_DIR = path.resolve(
	import.meta.dirname ?? __dirname,
	'../../../../testdata/vectors/v1',
)

interface StreamVector {
	name: string
	root: string
	srv: string
	secret_id: string
	file_id: string
	file_nonce: string
	plaintext: { repeat: string; len: number }
	file_len: number
	padded_len: number
	chunks: number
	blob_sha256: string
	blob_len: number
	blob_first: string
	blob_last: string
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

function loadStreamVectors(): StreamVector[] {
	const raw = fs.readFileSync(path.join(VEC_DIR, 'stream.json'), 'utf-8')
	return JSON.parse(raw) as StreamVector[]
}

function generatorPlaintext(repeat: string, length: number): Uint8Array {
	if (length === 0 && repeat === '') return new Uint8Array(0)
	if (repeat.length === 0) throw new Error('empty repeat')
	const out = new Uint8Array(length)
	for (let i = 0; i < length; i++) {
		out[i] = repeat.charCodeAt(i % repeat.length)
	}
	return out
}

/** Encrypt plaintext deterministically with the vector's parameters. */
async function encryptVector(
	cv: StreamVector,
): Promise<{ blob: Uint8Array; plaintext: Uint8Array }> {
	const plaintext = generatorPlaintext(cv.plaintext.repeat, cv.plaintext.len)
	if (plaintext.length !== cv.file_len) {
		throw new Error(
			`generator len ${plaintext.length} != file_len ${cv.file_len}`,
		)
	}
	// The same encryptor the app ships, with the vector's fixed nonce: a
	// change in its output fails these vectors.
	const blob = await encryptFile(
		hexToBytes(cv.root),
		hexToBytes(cv.srv),
		hexToBytes(cv.secret_id),
		hexToBytes(cv.file_id),
		plaintext,
		hexToBytes(cv.file_nonce),
	)
	return { blob, plaintext }
}

/** Read a stream to the end, concatenating chunks. */
async function readAll(
	iterable: AsyncIterable<Uint8Array>,
): Promise<Uint8Array> {
	const parts: Uint8Array[] = []
	for await (const chunk of iterable) parts.push(chunk)
	const total = parts.reduce((s, p) => s + p.length, 0)
	const out = new Uint8Array(total)
	let off = 0
	for (const p of parts) {
		out.set(p, off)
		off += p.length
	}
	return out
}

/** Wrap bytes in a ReadableStream. */
function bytesToStream(bytes: Uint8Array): ReadableStream<Uint8Array> {
	return new ReadableStream<Uint8Array>({
		start(controller) {
			controller.enqueue(bytes)
			controller.close()
		},
	})
}

/**
 * bytesToSplitStream delivers bytes the way a fetch body does: many values,
 * not one blob, with the sizes cycling through `sizes`.
 */
function bytesToSplitStream(
	bytes: Uint8Array,
	sizes: readonly number[],
): ReadableStream<Uint8Array> {
	const cuts: number[] = []
	let off = 0
	let i = 0
	while (off < bytes.length) {
		const size = sizes[i % sizes.length]
		if (size === undefined || size <= 0) throw new Error('bad size')
		off += size
		cuts.push(off)
		i++
	}
	return bytesToCutStream(bytes, cuts)
}

/**
 * bytesToCutStream delivers bytes as the values delimited by the given cut
 * points (clamped to the blob, sorted and deduplicated). No cuts is one value.
 */
function bytesToCutStream(
	bytes: Uint8Array,
	cuts: readonly number[],
): ReadableStream<Uint8Array> {
	const points = [
		...new Set(cuts.map((c) => Math.max(0, Math.min(bytes.length, c)))),
	]
		.filter((c) => c > 0 && c < bytes.length)
		.sort((a, b) => a - b)
	return new ReadableStream<Uint8Array>({
		start(controller) {
			let off = 0
			for (const cut of points) {
				controller.enqueue(bytes.slice(off, cut))
				off = cut
			}
			if (off < bytes.length) controller.enqueue(bytes.slice(off))
			controller.close()
		},
	})
}

/**
 * splitCutsArb generates delivery cut points of a blob: uniform ones plus
 * points that land on or one byte either side of a chunk or tag boundary
 * (§3.6), where a short read is most likely to be mistaken for a chunk.
 */
function splitCutsArb(chunk: number): fc.Arbitrary<number[]> {
	const step = chunk + TAG_SIZE
	const boundary = fc
		.tuple(
			fc.nat({ max: 64 }),
			fc.constantFrom(
				-1,
				0,
				1,
				-TAG_SIZE,
				TAG_SIZE - 1,
				TAG_SIZE,
				TAG_SIZE + 1,
			),
		)
		.map(([k, delta]) => FILE_NONCE_SIZE + k * step + delta)
	return fc.array(fc.oneof(boundary, fc.nat({ max: 8 * step })), {
		maxLength: 40,
	})
}

// ── Vector tests ────────────────────────────────────────────────────────────

describe('stream vectors (testdata/vectors/v1/stream.json)', () => {
	const vectors = loadStreamVectors()

	afterEach(() => {
		setChunkSize(CHUNK_SIZE)
	})

	it('every vector encrypts to the expected blob', async () => {
		for (const cv of vectors) {
			const { blob } = await encryptVector(cv)

			// blob_len
			expect(blob.length).toBe(cv.blob_len)

			// blob_sha256
			const hashBuf = await crypto.subtle.digest(
				'SHA-256',
				blob as unknown as BufferSource,
			)
			expect(bytesToHex(new Uint8Array(hashBuf))).toBe(cv.blob_sha256)

			// blob_first (first 32 bytes = 64 hex chars)
			expect(bytesToHex(blob.slice(0, 32))).toBe(cv.blob_first)

			// blob_last (last 32 bytes = 64 hex chars)
			expect(bytesToHex(blob.slice(blob.length - 32))).toBe(cv.blob_last)
		}
	})

	it('every vector decrypts back to the plaintext', async () => {
		for (const cv of vectors) {
			const { blob, plaintext } = await encryptVector(cv)
			const stream = bytesToStream(blob)
			const result = await decryptFile(
				hexToBytes(cv.root),
				hexToBytes(cv.srv),
				hexToBytes(cv.secret_id),
				hexToBytes(cv.file_id),
				cv.file_len,
				stream,
			)
			const got = await readAll(result)
			expect(bytesToHex(got)).toBe(bytesToHex(plaintext))
		}
	})
})

// ── Property tests ─────────────────────────────────────────────────────────

describe('stream properties', () => {
	const ROOT = new Uint8Array(32).fill(0x01)
	const SRV = new Uint8Array(32).fill(0xb0)
	const SECRET = new Uint8Array(16).fill(0xa0)
	const FILE_ID = new Uint8Array(16).fill(0x50)
	const NONCE = new Uint8Array(16).fill(0xc0)

	afterEach(() => {
		setChunkSize(CHUNK_SIZE)
	})

	it('round-trips at boundary sizes', async () => {
		await fc.assert(
			fc.asyncProperty(
				// Small chunks keep the run cheap; sizes cluster at the edges
				// where padding and the last-chunk flag change.
				fc.oneof(
					fc.constantFrom(0, 1, 63, 64, 65, 127, 128, 129, 255, 256, 257),
					fc.integer({ min: 0, max: 40 * 64 }),
				),
				async (size) => {
					setChunkSize(64)
					const plaintext = new Uint8Array(size)
					fillPseudoRandom(plaintext)
					const blob = await encryptFile(
						ROOT,
						SRV,
						SECRET,
						FILE_ID,
						plaintext,
						NONCE,
					)
					const result = await decryptFile(
						ROOT,
						SRV,
						SECRET,
						FILE_ID,
						size,
						bytesToStream(blob),
					)
					const got = await readAll(result)
					expect(got).toEqual(plaintext)
				},
			),
			{ numRuns: 200 },
		)
	})

	it('round-trips at chunk boundary sizes', async () => {
		const sizes = [
			0,
			1,
			255,
			256,
			CHUNK_SIZE - 1,
			CHUNK_SIZE,
			CHUNK_SIZE + 1,
			2 * CHUNK_SIZE,
		]
		for (const size of sizes) {
			const plaintext = new Uint8Array(size)
			fillPseudoRandom(plaintext)
			const blob = await encryptFile(
				ROOT,
				SRV,
				SECRET,
				FILE_ID,
				plaintext,
				NONCE,
			)
			const result = await decryptFile(
				ROOT,
				SRV,
				SECRET,
				FILE_ID,
				size,
				bytesToStream(blob),
			)
			const got = await readAll(result)
			expect(bytesToHex(got)).toBe(bytesToHex(plaintext))
		}
	})

	it('multi-chunk padding round-trips with small chunk size', async () => {
		setChunkSize(64)
		// With chunkSize=64, a 256-byte padded file spans 4 chunks.
		const plaintext = new Uint8Array(200)
		fillPseudoRandom(plaintext)
		const blob = await encryptFile(ROOT, SRV, SECRET, FILE_ID, plaintext, NONCE)
		const result = await decryptFile(
			ROOT,
			SRV,
			SECRET,
			FILE_ID,
			200,
			bytesToStream(blob),
		)
		const got = await readAll(result)
		expect(bytesToHex(got)).toBe(bytesToHex(plaintext))
	})

	it('flipped bit in any chunk fails auth', async () => {
		setChunkSize(64)
		const plaintext = new Uint8Array(200)
		fillPseudoRandom(plaintext)
		const blob = await encryptFile(ROOT, SRV, SECRET, FILE_ID, plaintext, NONCE)

		// Flip a bit in a middle chunk (not the header).
		const chunkOff = chunkOffset(1)
		for (let bit = 0; bit < 8; bit++) {
			const tampered = flipBit(blob, chunkOff + bit, bit)
			const result = await decryptFile(
				ROOT,
				SRV,
				SECRET,
				FILE_ID,
				200,
				bytesToStream(tampered),
			)
			await expect(readAll(result)).rejects.toThrow(ErrStreamAuth)
		}
	})

	it('dropped chunk fails', async () => {
		setChunkSize(64)
		const plaintext = new Uint8Array(200)
		fillPseudoRandom(plaintext)
		const blob = await encryptFile(ROOT, SRV, SECRET, FILE_ID, plaintext, NONCE)

		// Drop the last chunk.
		const dropped = blob.slice(0, blob.length - (64 + 16))
		const result = await decryptFile(
			ROOT,
			SRV,
			SECRET,
			FILE_ID,
			200,
			bytesToStream(dropped),
		)
		await expect(readAll(result)).rejects.toThrow(ErrStreamMissingLast)
	})

	it('duplicated chunk fails with trailing data', async () => {
		setChunkSize(64)
		const plaintext = new Uint8Array(200)
		fillPseudoRandom(plaintext)
		const blob = await encryptFile(ROOT, SRV, SECRET, FILE_ID, plaintext, NONCE)

		// Duplicate the last chunk.
		const lastChunk = blob.slice(blob.length - (64 + 16))
		const duplicated = new Uint8Array(blob.length + lastChunk.length)
		duplicated.set(blob)
		duplicated.set(lastChunk, blob.length)
		const result = await decryptFile(
			ROOT,
			SRV,
			SECRET,
			FILE_ID,
			200,
			bytesToStream(duplicated),
		)
		await expect(readAll(result)).rejects.toThrow(ErrStreamTrailingData)
	})

	it('reordered chunks fail auth', async () => {
		setChunkSize(64)
		const plaintext = new Uint8Array(200)
		fillPseudoRandom(plaintext)
		const blob = await encryptFile(ROOT, SRV, SECRET, FILE_ID, plaintext, NONCE)

		// Swap chunks 1 and 2 (after the header).
		const headerLen = 16
		const chunk1 = blob.slice(headerLen, headerLen + 64 + 16)
		const chunk2 = blob.slice(headerLen + 64 + 16, headerLen + 2 * (64 + 16))
		const reordered = new Uint8Array(blob.length)
		reordered.set(blob.slice(0, headerLen))
		reordered.set(chunk2, headerLen)
		reordered.set(chunk1, headerLen + 64 + 16)
		reordered.set(
			blob.slice(headerLen + 2 * (64 + 16)),
			headerLen + 2 * (64 + 16),
		)
		const result = await decryptFile(
			ROOT,
			SRV,
			SECRET,
			FILE_ID,
			200,
			bytesToStream(reordered),
		)
		await expect(readAll(result)).rejects.toThrow(ErrStreamAuth)
	})

	it('truncated stream fails', async () => {
		setChunkSize(64)
		const plaintext = new Uint8Array(200)
		fillPseudoRandom(plaintext)
		const blob = await encryptFile(ROOT, SRV, SECRET, FILE_ID, plaintext, NONCE)

		// Truncate mid-chunk.
		const truncated = blob.slice(0, blob.length - 20)
		const result = await decryptFile(
			ROOT,
			SRV,
			SECRET,
			FILE_ID,
			200,
			bytesToStream(truncated),
		)
		await expect(readAll(result)).rejects.toThrow()
	})

	it('wrong file length fails', async () => {
		setChunkSize(64)
		const plaintext = new Uint8Array(200)
		fillPseudoRandom(plaintext)
		const blob = await encryptFile(ROOT, SRV, SECRET, FILE_ID, plaintext, NONCE)

		// Decrypt with a smaller declared file length.
		const result = await decryptFile(
			ROOT,
			SRV,
			SECRET,
			FILE_ID,
			150,
			bytesToStream(blob),
		)
		await expect(readAll(result)).rejects.toThrow(ErrStreamBadPadding)
	})
})
// ── Chunk nonce layout ──────────────────────────────────────────────────────
// Pins the exact bytes of the STREAM chunk nonce (spec §3.6): bytes 0..2 are
// zero, bytes 3..10 hold the chunk index big-endian, byte 11 is the last-chunk
// flag. The same literals are pinned against suite1.chunkNonce in Go, so a
// byte-order change on either side fails both suites. The expected values are
// written out by hand from the spec, never derived from the implementation.

describe('chunk nonce layout', () => {
	const cases: { name: string; j: number; last: boolean; want: string }[] = [
		{ name: 'j=0', j: 0, last: false, want: '000000000000000000000000' },
		{ name: 'j=0 last', j: 0, last: true, want: '000000000000000000000001' },
		{ name: 'j=1', j: 1, last: false, want: '000000000000000000000100' },
		{ name: 'j=1 last', j: 1, last: true, want: '000000000000000000000101' },
		{ name: 'j=255', j: 255, last: false, want: '00000000000000000000ff00' },
		{
			name: 'j=255 last',
			j: 255,
			last: true,
			want: '00000000000000000000ff01',
		},
		{
			name: 'j=256',
			j: 256,
			last: false,
			want: '000000000000000000010000',
		},
		{
			name: 'j=256 last',
			j: 256,
			last: true,
			want: '000000000000000000010001',
		},
		{
			name: 'j=65535',
			j: 65535,
			last: false,
			want: '000000000000000000ffff00',
		},
		{
			name: 'j=65535 last',
			j: 65535,
			last: true,
			want: '000000000000000000ffff01',
		},
		{
			name: 'j=2^32',
			j: 2 ** 32,
			last: false,
			want: '000000000000010000000000',
		},
		{
			name: 'j=2^32 last',
			j: 2 ** 32,
			last: true,
			want: '000000000000010000000001',
		},
		{
			name: 'j=2^40',
			j: 2 ** 40,
			last: false,
			want: '000000000001000000000000',
		},
		{
			name: 'j=2^40 last',
			j: 2 ** 40,
			last: true,
			want: '000000000001000000000001',
		},
		{
			name: 'j=2^53-1',
			j: Number.MAX_SAFE_INTEGER,
			last: false,
			want: '000000001fffffffffffff00',
		},
		{
			name: 'j=2^53-1 last',
			j: Number.MAX_SAFE_INTEGER,
			last: true,
			want: '000000001fffffffffffff01',
		},
	]

	for (const c of cases) {
		it(`${c.name} (last=${c.last})`, () => {
			expect(bytesToHex(chunkNonce(c.j, c.last))).toBe(c.want)
		})
	}
})

// ── Chunk nonce properties ─────────────────────────────────────────────────

describe('chunk nonce properties', () => {
	it('encodes any safe chunk index big-endian with the flag last', () => {
		fc.assert(
			fc.property(
				fc.integer({ min: 0, max: Number.MAX_SAFE_INTEGER }),
				fc.boolean(),
				(j, last) => {
					const nonce = chunkNonce(j, last)
					expect(nonce.length).toBe(CHUNK_NONCE_SIZE)
					// Bytes 0..2 stay zero: the counter fills the low 8 bytes.
					expect(Array.from(nonce.subarray(0, 3))).toEqual([0, 0, 0])
					// Byte 11 is the last-chunk flag.
					expect(nonce[11]).toBe(last ? 0x01 : 0x00)
					// Bytes 3..10 decode big-endian back to j.
					let decoded = 0
					for (const byte of nonce.subarray(3, 11)) {
						decoded = decoded * 256 + byte
					}
					expect(decoded).toBe(j)
				},
			),
			{ numRuns: 500 },
		)
	})
})

// ── Delivery splits (a fetch body arrives in pieces) ────────────────────────
// A download body is whatever the network delivered, never one blob: real
// browsers hand out 16–64 KiB values. decryptFile must read a whole chunk
// (chunkSize + TAG_SIZE bytes) however many values carry it, and take a short
// read only at end of stream, where the last chunk legitimately ends.

describe('stream delivery splits', () => {
	const ROOT = new Uint8Array(32).fill(0x31)
	const SRV = new Uint8Array(32).fill(0x32)
	const SECRET = new Uint8Array(16).fill(0x33)
	const FILE_ID = new Uint8Array(16).fill(0x34)
	const NONCE = new Uint8Array(16).fill(0x35)

	afterEach(() => {
		setChunkSize(CHUNK_SIZE)
	})

	it('decrypts a multi-chunk file delivered one byte at a time', async () => {
		setChunkSize(64)
		const plaintext = new Uint8Array(200)
		fillPseudoRandom(plaintext)
		const blob = await encryptFile(ROOT, SRV, SECRET, FILE_ID, plaintext, NONCE)

		const got = await readAll(
			await decryptFile(
				ROOT,
				SRV,
				SECRET,
				FILE_ID,
				plaintext.length,
				bytesToSplitStream(blob, [1]),
			),
		)
		expect(got).toEqual(plaintext)
	})

	it('decrypts a multi-chunk file delivered in 16 KiB values', async () => {
		setChunkSize(64 * 1024)
		const plaintext = new Uint8Array(200_000)
		fillPseudoRandom(plaintext)
		const blob = await encryptFile(ROOT, SRV, SECRET, FILE_ID, plaintext, NONCE)

		// 16 KiB values: smaller than a chunk, the shape the network produces.
		const got = await readAll(
			await decryptFile(
				ROOT,
				SRV,
				SECRET,
				FILE_ID,
				plaintext.length,
				bytesToSplitStream(blob, [16 * 1024]),
			),
		)
		expect(got).toEqual(plaintext)
	})

	it('decrypts a multi-chunk file whatever the delivery split points', async () => {
		await fc.assert(
			fc.asyncProperty(
				fc.integer({ min: 0, max: 3 * 64 }),
				splitCutsArb(64),
				async (size, cuts) => {
					setChunkSize(64)
					const plaintext = new Uint8Array(size)
					fillPseudoRandom(plaintext)
					const blob = await encryptFile(
						ROOT,
						SRV,
						SECRET,
						FILE_ID,
						plaintext,
						NONCE,
					)
					const got = await readAll(
						await decryptFile(
							ROOT,
							SRV,
							SECRET,
							FILE_ID,
							size,
							bytesToCutStream(blob, cuts),
						),
					)
					expect(got).toEqual(plaintext)
				},
			),
			{ numRuns: 100 },
		)
	})

	it('rejects a tampered, truncated or extended blob whatever the delivery', async () => {
		await fc.assert(
			fc.asyncProperty(
				fc.constantFrom('flip', 'truncate', 'extend'),
				fc.nat({ max: 400 }),
				splitCutsArb(64),
				async (mutation, index, cuts) => {
					setChunkSize(64)
					const plaintext = new Uint8Array(200)
					fillPseudoRandom(plaintext)
					const blob = await encryptFile(
						ROOT,
						SRV,
						SECRET,
						FILE_ID,
						plaintext,
						NONCE,
					)

					let bad: Uint8Array
					if (mutation === 'flip') {
						bad = new Uint8Array(blob)
						const at = index % bad.length
						bad[at] = (bad[at] ?? 0) ^ 0x01
					} else if (mutation === 'truncate') {
						// Drop at least one byte; never nothing.
						const keep = Math.min(index % blob.length, blob.length - 1)
						bad = blob.slice(0, keep)
					} else {
						bad = new Uint8Array(blob.length + 1 + (index % 32))
						bad.set(blob)
					}

					await expect(
						(async () =>
							readAll(
								await decryptFile(
									ROOT,
									SRV,
									SECRET,
									FILE_ID,
									plaintext.length,
									bytesToCutStream(bad, cuts),
								),
							))(),
					).rejects.toThrow()
				},
			),
			{ numRuns: 100 },
		)
	})
})
