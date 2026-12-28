/**
 * Request file stream tests (spec §4.3, §3.6, §7).
 *
 * Vector tests: every case in testdata/vectors/v1/request_stream.json, read
 * from the repo file, never copied. Checks blob_sha256, blob_len,
 * blob_first/last and the decrypt round trip. The Go suite
 * (internal/suite2/stream_vectors_test.go) checks the same file, so a drifted
 * AAD or file key schedule fails on one of the two sides.
 *
 * Properties: decrypt(encrypt(x)) = x, a flipped byte fails authentication,
 * and the request id, the file id and the root are all bound by the key.
 */

import * as fs from 'node:fs'
import * as path from 'node:path'
import * as fc from 'fast-check'
import { describe, expect, it } from 'vite-plus/test'
import { CHUNK_SIZE, setChunkSize } from './stream'
import {
	decryptRequestFile,
	deriveKeys,
	encryptRequestFile,
	openWithRoot,
	sealWithSender,
	senderContext,
} from './suite2'

const VEC_DIR = path.resolve(
	import.meta.dirname ?? __dirname,
	'../../../../testdata/vectors/v1',
)

interface RequestStreamVector {
	name: string
	root: string
	request_id: string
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
	const out = new Uint8Array(hex.length / 2)
	for (let i = 0; i < out.length; i++) {
		out[i] = Number.parseInt(hex.slice(i * 2, i * 2 + 2), 16)
	}
	return out
}

function bytesToHex(b: Uint8Array): string {
	let s = ''
	for (const v of b) s += v.toString(16).padStart(2, '0')
	return s
}

function generatorPlaintext(repeat: string, length: number): Uint8Array {
	const out = new Uint8Array(length)
	for (let i = 0; i < length; i++) out[i] = repeat.charCodeAt(i % repeat.length)
	return out
}

async function sha256Hex(b: Uint8Array): Promise<string> {
	const digest = await crypto.subtle.digest('SHA-256', b as BufferSource)
	return bytesToHex(new Uint8Array(digest))
}

function loadVectors(): RequestStreamVector[] {
	const raw = fs.readFileSync(
		path.join(VEC_DIR, 'request_stream.json'),
		'utf-8',
	)
	return JSON.parse(raw) as RequestStreamVector[]
}

/** Bytes over a ReadableStream, so the decryptor sees the same shape as fetch. */
function streamOf(bytes: Uint8Array): ReadableStream<Uint8Array> {
	return new ReadableStream<Uint8Array>({
		start(controller) {
			controller.enqueue(bytes)
			controller.close()
		},
	})
}

/**
 * streamOfSplit delivers the bytes in values of the given sizes, cycling
 * through them: a fetch body arrives in 16–64 KiB values, not one blob.
 */
function streamOfSplit(
	bytes: Uint8Array,
	sizes: readonly number[],
): ReadableStream<Uint8Array> {
	return new ReadableStream<Uint8Array>({
		start(controller) {
			let off = 0
			let i = 0
			while (off < bytes.length) {
				const size = sizes[i % sizes.length]
				if (size === undefined || size <= 0) throw new Error('bad size')
				const end = Math.min(off + size, bytes.length)
				controller.enqueue(bytes.slice(off, end))
				off = end
				i++
			}
			controller.close()
		},
	})
}

/** Read an async iterable of plaintext parts into one byte array. */
async function drain(iter: AsyncIterable<Uint8Array>): Promise<Uint8Array> {
	const parts: Uint8Array[] = []
	for await (const part of iter) parts.push(part)
	const total = parts.reduce((n, p) => n + p.length, 0)
	const out = new Uint8Array(total)
	let off = 0
	for (const p of parts) {
		out.set(p, off)
		off += p.length
	}
	return out
}

describe('request stream vectors (testdata/vectors/v1/request_stream.json)', () => {
	const vectors = loadVectors()

	it('has at least one case', () => {
		expect(vectors.length).toBeGreaterThan(0)
	})

	for (const cv of vectors) {
		it(`encrypts ${cv.name} byte for byte`, async () => {
			const root = hexToBytes(cv.root)
			const requestId = hexToBytes(cv.request_id)
			const fileId = hexToBytes(cv.file_id)
			const nonce = hexToBytes(cv.file_nonce)
			const plain = generatorPlaintext(cv.plaintext.repeat, cv.plaintext.len)
			expect(plain.length).toBe(cv.file_len)

			// The same encryptor the app ships, with the vector's fixed nonce.
			const blob = await encryptRequestFile(
				root,
				requestId,
				fileId,
				plain,
				nonce,
			)

			expect(blob.length).toBe(cv.blob_len)
			expect(await sha256Hex(blob)).toBe(cv.blob_sha256)
			const hex = bytesToHex(blob)
			expect(hex.slice(0, 64)).toBe(cv.blob_first)
			expect(hex.slice(-64)).toBe(cv.blob_last)
		})

		it(`decrypts ${cv.name} back to the plaintext`, async () => {
			const root = hexToBytes(cv.root)
			const requestId = hexToBytes(cv.request_id)
			const fileId = hexToBytes(cv.file_id)
			const nonce = hexToBytes(cv.file_nonce)
			const plain = generatorPlaintext(cv.plaintext.repeat, cv.plaintext.len)
			// The same encryptor the app ships, with the vector's fixed nonce.
			const blob = await encryptRequestFile(
				root,
				requestId,
				fileId,
				plain,
				nonce,
			)

			const iter = await decryptRequestFile(
				root,
				requestId,
				fileId,
				cv.file_len,
				streamOf(blob),
			)
			const parts: Uint8Array[] = []
			for await (const part of iter) parts.push(part)
			const total = parts.reduce((n, p) => n + p.length, 0)
			const out = new Uint8Array(total)
			let off = 0
			for (const p of parts) {
				out.set(p, off)
				off += p.length
			}
			expect(bytesToHex(out)).toBe(bytesToHex(plain))
		})
	}
})

describe('request stream round trip (properties)', () => {
	const root = new Uint8Array(32).fill(7)
	const requestId = new Uint8Array(16).fill(9)
	const fileId = new Uint8Array(16).fill(11)

	it('decrypts what it encrypts at boundary sizes', async () => {
		for (const n of [0, 1, 255, 256, 257, 1024, 3000]) {
			const plain = new Uint8Array(n).map((_, i) => i & 0xff)
			const blob = await encryptRequestFile(root, requestId, fileId, plain)
			const iter = await decryptRequestFile(
				root,
				requestId,
				fileId,
				n,
				streamOf(blob),
			)
			const parts: Uint8Array[] = []
			for await (const part of iter) parts.push(part)
			const total = parts.reduce((acc, p) => acc + p.length, 0)
			const out = new Uint8Array(total)
			let off = 0
			for (const p of parts) {
				out.set(p, off)
				off += p.length
			}
			expect(bytesToHex(out)).toBe(bytesToHex(plain))
		}
	})

	it('round-trips arbitrary plaintexts', async () => {
		await fc.assert(
			fc.asyncProperty(fc.uint8Array({ maxLength: 5000 }), async (plain) => {
				const blob = await encryptRequestFile(root, requestId, fileId, plain)
				const iter = await decryptRequestFile(
					root,
					requestId,
					fileId,
					plain.length,
					streamOf(blob),
				)
				const parts: Uint8Array[] = []
				for await (const part of iter) parts.push(part)
				const total = parts.reduce((n, p) => n + p.length, 0)
				const out = new Uint8Array(total)
				let off = 0
				for (const p of parts) {
					out.set(p, off)
					off += p.length
				}
				return bytesToHex(out) === bytesToHex(plain)
			}),
			{ numRuns: 25 },
		)
	})

	it('decrypts a multi-chunk file delivered in network-sized values', async () => {
		setChunkSize(64)
		try {
			const plain = new Uint8Array(300).map((_, i) => (i * 3) & 0xff)
			const blob = await encryptRequestFile(root, requestId, fileId, plain)
			// Values smaller than a chunk, the shape a download body has.
			const got = await drain(
				await decryptRequestFile(
					root,
					requestId,
					fileId,
					plain.length,
					streamOfSplit(blob, [1, 7, 64, 17, 100]),
				),
			)
			expect(bytesToHex(got)).toBe(bytesToHex(plain))
		} finally {
			setChunkSize(CHUNK_SIZE)
		}
	})

	it('round-trips a multi-chunk file with arbitrary delivery sizes', async () => {
		await fc.assert(
			fc.asyncProperty(
				fc.array(fc.integer({ min: 1, max: 200 }), { maxLength: 40 }),
				async (sizes) => {
					setChunkSize(64)
					try {
						const plain = new Uint8Array(250).map((_, i) => (i * 5) & 0xff)
						const blob = await encryptRequestFile(
							root,
							requestId,
							fileId,
							plain,
						)
						const got = await drain(
							await decryptRequestFile(
								root,
								requestId,
								fileId,
								plain.length,
								streamOfSplit(blob, sizes.length > 0 ? sizes : [1]),
							),
						)
						return bytesToHex(got) === bytesToHex(plain)
					} finally {
						setChunkSize(CHUNK_SIZE)
					}
				},
			),
			{ numRuns: 40 },
		)
	})

	it('binds the request id, the file id and the root', async () => {
		const plain = new Uint8Array(300).fill(3)
		const blob = await encryptRequestFile(root, requestId, fileId, plain)
		const others = [
			{ root: new Uint8Array(32).fill(8), req: requestId, file: fileId },
			{ root, req: new Uint8Array(16).fill(10), file: fileId },
			{ root, req: requestId, file: new Uint8Array(16).fill(12) },
		]
		for (const o of others) {
			const iter = await decryptRequestFile(
				o.root,
				o.req,
				o.file,
				plain.length,
				streamOf(blob),
			)
			await expect(
				(async () => {
					for await (const _ of iter) {
						// drain
					}
				})(),
			).rejects.toThrow()
		}
	})

	it('rejects a flipped ciphertext byte', async () => {
		const plain = new Uint8Array(400).fill(5)
		const blob = await encryptRequestFile(root, requestId, fileId, plain)
		const tampered = new Uint8Array(blob)
		tampered[tampered.length - 1] = (tampered[tampered.length - 1] ?? 0) ^ 0x01
		const iter = await decryptRequestFile(
			root,
			requestId,
			fileId,
			plain.length,
			streamOf(tampered),
		)
		await expect(
			(async () => {
				for await (const _ of iter) {
					// drain
				}
			})(),
		).rejects.toThrow()
	})
})

describe('response files and the envelope share one root (§4.3)', () => {
	it('the root that opens the envelope decrypts the sender files', async () => {
		const m = new Uint8Array(32).fill(0x21)
		const requestId = new Uint8Array(16).fill(0x42)
		const keys = await deriveKeys(m, requestId)

		// Sender side: one HPKE context, the envelope sealed under it.
		const sender = await senderContext(keys.pk, keys.r, requestId)
		const payload = new TextEncoder().encode(
			'{"kind":"files","text":"see attached","files":[]}',
		)
		const envelope = await sealWithSender(sender, requestId, payload)

		// Requester side: opening the envelope yields the same root.
		const opened = await openWithRoot(m, requestId, envelope)
		expect(bytesToHex(opened.payload)).toBe(bytesToHex(payload))
		expect(bytesToHex(opened.root)).toBe(bytesToHex(sender.root))

		// A file encrypted with the sender root decrypts with the opened one.
		const fileId = new Uint8Array(16).fill(0x55)
		const plain = new Uint8Array(4321).map((_, i) => (i * 7) & 0xff)
		const blob = await encryptRequestFile(sender.root, requestId, fileId, plain)
		const iter = await decryptRequestFile(
			opened.root,
			requestId,
			fileId,
			plain.length,
			streamOf(blob),
		)
		const parts: Uint8Array[] = []
		for await (const part of iter) parts.push(part)
		const total = parts.reduce((n, p) => n + p.length, 0)
		const out = new Uint8Array(total)
		let off = 0
		for (const p of parts) {
			out.set(p, off)
			off += p.length
		}
		expect(bytesToHex(out)).toBe(bytesToHex(plain))
	})
})
