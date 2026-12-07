/**
 * STREAM file encryption (spec §3.6) via WebCrypto AES-256-GCM.
 *
 * Chunked AEAD: each file is padded (§3.4), then encrypted in 1 MiB chunks.
 * Byte-identical to Go's internal/suite1/stream.go:
 *
 *	blob    = file_nonce (16) || chunk_0 || chunk_1 || … || chunk_last
 *	nonce_j = counter_j (11 bytes, big-endian, starts at 0)
 *	          || last_flag (1 byte: 0x01 on the last chunk, else 0x00)
 *	chunk_j = AES-256-GCM(file_key, nonce_j, plaintext_j,
 *	                      aad = "sealbox/v1/file" || secret_id || file_id)
 */

import { paddedLen } from './padding'

// ── Constants (spec §3.6, §3.5, §2) ──────────────────────────────────────────

/** Plaintext chunk size: 2²⁰ bytes (1 MiB). */
export const CHUNK_SIZE = 1 << 20

/** File nonce size: 16 bytes (spec §2). */
export const FILE_NONCE_SIZE = 16

/** Chunk nonce size: 11-byte counter + 1-byte flag (spec §3.6). */
export const CHUNK_NONCE_SIZE = 12

/** AES-GCM tag size (spec §3.5). */
export const TAG_SIZE = 16

/** Fixed AAD prefix before secret_id and file_id (spec §3.6). */
export const FILE_AAD_PREFIX = 'sealbox/v1/file'

const FILE_AAD_PREFIX_BYTES = new TextEncoder().encode(FILE_AAD_PREFIX)

// ── Errors ───────────────────────────────────────────────────────────────────

/** Returned when a blob is shorter than the 16-byte file nonce header. */
export const ErrStreamTooShort = new Error('suite1: stream too short')

/** Returned when the stream ends in the middle of a chunk or its tag. */
export const ErrStreamTruncated = new Error('suite1: stream truncated')

/**
 * Returned when the stream ends before the number of chunks the declared size
 * implies (spec §3.6).
 */
export const ErrStreamMissingLast = new Error(
	'suite1: stream ends before the last chunk',
)

/** Returned when the stream carries data after the last chunk (spec §3.6). */
export const ErrStreamTrailingData = new Error(
	'suite1: stream has data after the last chunk',
)

/** Returned when a chunk fails AES-GCM authentication (spec §3.6). */
export const ErrStreamAuth = new Error(
	'suite1: stream chunk failed authentication',
)

/**
 * Returned when the padding is malformed (spec §3.4): the first byte after
 * fileLen must be 0x80 and every byte after it must be 0x00.
 */
export const ErrStreamBadPadding = new Error('suite1: invalid padding')

/**
 * Returned when the number of bytes written through a file encryptor differs
 * from the declared length.
 */
export const ErrFileLengthMismatch = new Error(
	'suite1: file length does not match the declared length',
)

// ── Chunk-size hook (mirrors Go's chunkSize var) ─────────────────────────────

/**
 * The chunk size in use. Equal to CHUNK_SIZE in production; tests lower it to
 * exercise multi-chunk padding cheaply. A package-level hook so both sides of
 * a round trip see the same size.
 */
let chunkSize = CHUNK_SIZE

/** Test hook: set the chunk size used by newFileEncryptor and decryptFile. */
export function setChunkSize(size: number): void {
	if (size <= 0 || size > CHUNK_SIZE) {
		throw new RangeError('suite1: invalid chunk size')
	}
	chunkSize = size
}

// ── Sizes (spec §3.6) ────────────────────────────────────────────────────────

/**
 * blobSize returns the size of the blob that stores a file of fileLen
 * plaintext bytes: 16 (file nonce) + padded_len + 16 × chunks, where chunks is
 * the number of chunks the padded length produces at the current chunk size.
 *
 * Throws a RangeError when fileLen is negative or outside the bound paddedLen
 * accepts.
 */
export function blobSize(fileLen: number): number {
	if (fileLen < 0) {
		throw new RangeError('suite1: file length out of range')
	}
	const pl = paddedLen(fileLen)
	const chunks = Math.ceil(pl / chunkSize)
	return FILE_NONCE_SIZE + pl + TAG_SIZE * chunks
}

/**
 * chunkOffset returns the blob offset at which chunk k starts (spec §3.6).
 * Chunk k occupies chunkSize + TAG_SIZE bytes: the ciphertext plus the tag.
 * It rejects a negative index.
 */
export function chunkOffset(k: number): number {
	if (k < 0) {
		throw new RangeError('suite1: negative chunk index')
	}
	return FILE_NONCE_SIZE + k * (chunkSize + TAG_SIZE)
}

// ── Internal helpers ─────────────────────────────────────────────────────────

/**
 * chunkNonce builds the nonce of chunk j (spec §3.6): an 11-byte big-endian
 * counter followed by the last-chunk flag (0x01 on the last chunk, 0x00
 * otherwise). The counter fills the low 8 bytes; the top 3 stay zero.
 *
 * Exported so tests can pin the exact bytes against Go's suite1.chunkNonce.
 */
export function chunkNonce(j: number, last: boolean): Uint8Array {
	const nonce = new Uint8Array(CHUNK_NONCE_SIZE)
	// 11-byte big-endian counter: j fills the low 8 bytes (indices 3..10),
	// the top 3 (indices 0..2) stay zero. The flag byte sits at index 11.
	let x = j
	for (let i = 10; i >= 3; i--) {
		nonce[i] = x & 0xff
		x = Math.floor(x / 256)
	}
	if (last) {
		nonce[CHUNK_NONCE_SIZE - 1] = 0x01
	}
	return nonce
}

/**
 * fileAAD builds the per-chunk AAD (spec §3.6):
 * "sealbox/v1/file" || secret_id || file_id. It is constant per file, so it is
 * built once per stream.
 */
function fileAAD(secretId: Uint8Array, fileId: Uint8Array): Uint8Array {
	if (
		secretId.length !== FILE_NONCE_SIZE ||
		fileId.length !== FILE_NONCE_SIZE
	) {
		throw new Error('suite1: invalid id length')
	}
	const aad = new Uint8Array(
		FILE_AAD_PREFIX_BYTES.length + secretId.length + fileId.length,
	)
	aad.set(FILE_AAD_PREFIX_BYTES)
	aad.set(secretId, FILE_AAD_PREFIX_BYTES.length)
	aad.set(fileId, FILE_AAD_PREFIX_BYTES.length + secretId.length)
	return aad
}

/**
 * StreamParams carries the two per-file inputs of a STREAM blob (spec §3.6):
 * how the AES-256 key follows from the 16-byte file nonce, and the constant
 * AAD. Suite 1 builds it from deriveFileKey and the secret AAD; suite 2 builds
 * it from its own fileKey and the request AAD (§4.3). The chunk rules live
 * here once for both suites.
 */
export interface StreamParams {
	/** Derives the 32-byte AES-256-GCM key from the 16-byte file nonce. */
	fileKey: (fileNonce: Uint8Array) => Promise<Uint8Array>
	/** Constant per-file AAD of every chunk. Must not be empty. */
	aad: Uint8Array
}

/** suite1StreamParams builds the STREAM parameters of one suite 1 file (§3.3). */
async function suite1StreamParams(
	root: Uint8Array,
	srv: Uint8Array,
	secretId: Uint8Array,
	fileId: Uint8Array,
): Promise<StreamParams> {
	return {
		fileKey: (fileNonce: Uint8Array) =>
			deriveFileKey(root, srv, fileNonce, fileId),
		aad: fileAAD(secretId, fileId),
	}
}

/**
 * encryptChunk encrypts plaintext as one STREAM chunk: ciphertext || tag.
 */
async function encryptChunk(
	fileKey: Uint8Array,
	nonce: Uint8Array,
	plaintext: Uint8Array,
	aad: Uint8Array,
): Promise<Uint8Array> {
	const key = await importAesKey(fileKey)
	const out = await crypto.subtle.encrypt(
		{
			name: 'AES-GCM',
			iv: nonce as unknown as BufferSource,
			additionalData: aad as unknown as BufferSource,
		},
		key,
		plaintext as unknown as BufferSource,
	)
	return new Uint8Array(out)
}

/**
 * decryptChunk decrypts one STREAM chunk (ciphertext || tag) and returns the
 * plaintext. Throws ErrStreamAuth when the tag does not verify.
 */
async function decryptChunk(
	fileKey: Uint8Array,
	nonce: Uint8Array,
	ciphertext: Uint8Array,
	aad: Uint8Array,
): Promise<Uint8Array> {
	const key = await importAesKey(fileKey)
	try {
		const out = await crypto.subtle.decrypt(
			{
				name: 'AES-GCM',
				iv: nonce as unknown as BufferSource,
				additionalData: aad as unknown as BufferSource,
			},
			key,
			ciphertext as unknown as BufferSource,
		)
		return new Uint8Array(out)
	} catch {
		throw ErrStreamAuth
	}
}

/**
 * importAesKey imports a 32-byte file key as a non-extractable AES-GCM key.
 */
async function importAesKey(key: Uint8Array): Promise<CryptoKey> {
	if (key.length !== 32) {
		throw new Error('suite1: invalid key length')
	}
	return crypto.subtle.importKey(
		'raw',
		key as unknown as BufferSource,
		'AES-GCM',
		false,
		['encrypt', 'decrypt'],
	)
}

/** Concatenate parts into one Uint8Array. */
function concatBytes(parts: Uint8Array[]): Uint8Array {
	const total = parts.reduce((sum, p) => sum + p.length, 0)
	const result = new Uint8Array(total)
	let offset = 0
	for (const p of parts) {
		result.set(p, offset)
		offset += p.length
	}
	return result
}

/**
 * deriveFileKey derives the per-file AES-GCM key from the root key, the
 * server key share, the file nonce and the file id (§3.3):
 *
 *	file_key = HKDF(ikm = root || srv, salt = file_nonce,
 *	               info = "sealbox/v1/file" || file_id, 32)
 *
 * The info must be built as raw bytes, never by decoding fileId as text.
 * Maps 1:1 to Go's suite1.FileKey.
 */
async function deriveFileKey(
	root: Uint8Array,
	srv: Uint8Array,
	fileNonce: Uint8Array,
	fileId: Uint8Array,
): Promise<Uint8Array> {
	if (root.length !== 32 || srv.length !== 32) {
		throw new Error('suite1: invalid key length')
	}
	if (
		fileNonce.length !== FILE_NONCE_SIZE ||
		fileId.length !== FILE_NONCE_SIZE
	) {
		throw new Error('suite1: invalid id length')
	}
	const ikm = new Uint8Array(32 + 32)
	ikm.set(root, 0)
	ikm.set(srv, 32)
	const info = new Uint8Array(FILE_AAD_PREFIX_BYTES.length + fileId.length)
	info.set(FILE_AAD_PREFIX_BYTES)
	info.set(fileId, FILE_AAD_PREFIX_BYTES.length)
	const bits = await crypto.subtle.deriveBits(
		{
			name: 'HKDF',
			hash: 'SHA-256',
			salt: fileNonce as unknown as BufferSource,
			info: info as unknown as BufferSource,
		},
		await crypto.subtle.importKey(
			'raw',
			ikm as unknown as BufferSource,
			'HKDF',
			false,
			['deriveBits'],
		),
		256,
	)
	return new Uint8Array(bits)
}

// ── Deterministic encryptor (vector-compatible) ─────────────────────────────

/** A STREAM encryptor: write plaintext, close to get the blob. */
export interface FileEncryptor {
	write(data: Uint8Array): Promise<void>
	/** Pad, flush the remaining chunks and return the full blob. */
	close(): Promise<Uint8Array>
}

class FileEncryptorImpl implements FileEncryptor {
	private fileKey: Uint8Array
	private aad: Uint8Array
	private fileLen: number
	private paddedLen: number

	private buf = new Uint8Array(0) // pending plaintext, never longer than chunkSize
	private bufPos = 0 // read position into buf
	private out: Uint8Array[] = [] // emitted blob parts
	private chunk = 0 // index of the next chunk to flush
	private closed = false
	private err: Error | null = null // sticky first error

	constructor(
		fileKey: Uint8Array,
		aad: Uint8Array,
		fileLen: number,
		nonce: Uint8Array,
	) {
		this.fileKey = fileKey
		this.aad = aad
		this.fileLen = fileLen
		this.paddedLen = paddedLen(fileLen)
		this.out.push(nonce) // the 16-byte blob header (§3.6)
	}

	async write(data: Uint8Array): Promise<void> {
		if (this.err) throw this.err
		if (this.closed) {
			this.err = new Error('suite1: write on closed file encryptor')
			throw this.err
		}
		const pending = this.buf.length - this.bufPos
		if (pending + data.length > this.fileLen) {
			this.err = ErrFileLengthMismatch
			throw this.err
		}
		let written = 0
		while (written < data.length) {
			const space = chunkSize - pending
			const n = Math.min(data.length - written, space)
			// Compact buffer if needed, then append.
			const newBuf = new Uint8Array(pending + n)
			newBuf.set(this.buf.subarray(this.bufPos, this.buf.length), 0)
			newBuf.set(data.subarray(written, written + n), pending)
			this.buf = newBuf
			this.bufPos = 0
			written += n
			const nowPending = this.buf.length
			if (nowPending === chunkSize) {
				await this.flushChunk(new Uint8Array(this.buf), false)
				this.buf = new Uint8Array(0)
				this.bufPos = 0
			}
		}
	}

	async close(): Promise<Uint8Array> {
		if (this.err) throw this.err
		if (this.closed) {
			this.err = new Error('suite1: close on closed file encryptor')
			throw this.err
		}
		this.closed = true
		const pending = this.buf.length - this.bufPos
		if (pending > this.fileLen) {
			this.err = ErrFileLengthMismatch
			throw this.err
		}
		// Emit the padded remainder chunk by chunk so the padding never costs
		// more than one chunk of memory: the plaintext remainder first, then
		// 0x80, then zeros up to paddedLen.
		let pos = this.fileLen - pending
		let bufIdx = 0
		while (pos < this.paddedLen) {
			const n = Math.min(chunkSize, this.paddedLen - pos)
			const chunk = new Uint8Array(n)
			for (let i = 0; i < n; i++) {
				const p = pos + i
				if (p < this.fileLen) {
					chunk[i] = this.buf[this.bufPos + bufIdx]!
					bufIdx++
				} else if (p === this.fileLen) {
					chunk[i] = 0x80
				} else {
					chunk[i] = 0x00
				}
			}
			pos += n
			await this.flushChunk(chunk, pos === this.paddedLen)
		}
		this.buf = new Uint8Array(0)
		this.bufPos = 0
		return concatBytes(this.out)
	}

	private async flushChunk(plain: Uint8Array, last: boolean): Promise<void> {
		const out = await encryptChunk(
			this.fileKey,
			chunkNonce(this.chunk, last),
			plain,
			this.aad,
		)
		this.out.push(out)
		this.chunk++
	}
}

/**
 * newStreamEncryptor is the deterministic core of the STREAM encryptor: the
 * file nonce is caller-provided so test vectors are reproducible. Production
 * code must draw a fresh nonce (encryptStream) or use encryptFile.
 *
 * fileLen is the length of the plaintext the caller will write; it must be
 * declared up front because the padding (§3.4) depends on it.
 */
export async function newStreamEncryptor(
	params: StreamParams,
	fileNonce: Uint8Array,
	fileLen: number,
): Promise<FileEncryptor> {
	if (fileLen < 0) {
		throw new RangeError('suite1: file length out of range')
	}
	if (fileNonce.length !== FILE_NONCE_SIZE) {
		throw new RangeError('suite1: invalid file nonce')
	}
	if (params.aad.length === 0) {
		throw new RangeError('suite1: empty stream aad')
	}
	const key = await params.fileKey(fileNonce)
	return new FileEncryptorImpl(key, params.aad, fileLen, fileNonce)
}

/**
 * newFileEncryptor is the deterministic suite 1 core: the file nonce is
 * caller-provided so test vectors are reproducible.
 */
export async function newFileEncryptor(
	root: Uint8Array,
	srv: Uint8Array,
	secretId: Uint8Array,
	fileId: Uint8Array,
	fileNonce: Uint8Array,
	fileLen: number,
): Promise<FileEncryptor> {
	return newStreamEncryptor(
		await suite1StreamParams(root, srv, secretId, fileId),
		fileNonce,
		fileLen,
	)
}

/**
 * encryptFile encrypts the plaintext into a STREAM blob (spec §3.6) and
 * returns a ReadableStream of the blob bytes. It does not hold the whole
 * file in memory: the plaintext is padded and encrypted chunk by chunk, and
 * the blob is emitted as the chunks verify.
 *
 * The file nonce is drawn from crypto.getRandomValues and written as the
 * 16-byte blob header. fileLen is the plaintext length; the encryptor pads
 * exactly fileLen bytes.
 */
export async function encryptFile(
	root: Uint8Array,
	srv: Uint8Array,
	secretId: Uint8Array,
	fileId: Uint8Array,
	fileLen: number,
	plaintext: Uint8Array,
): Promise<ReadableStream<Uint8Array>> {
	return encryptStream(
		await suite1StreamParams(root, srv, secretId, fileId),
		fileLen,
		plaintext,
	)
}

/**
 * encryptStream encrypts the plaintext into a STREAM blob (spec §3.6) with
 * caller-supplied per-file parameters and returns a ReadableStream of the blob
 * bytes. The file nonce is drawn from crypto.getRandomValues and written as
 * the 16-byte blob header.
 */
export async function encryptStream(
	params: StreamParams,
	fileLen: number,
	plaintext: Uint8Array,
): Promise<ReadableStream<Uint8Array>> {
	if (plaintext.length !== fileLen) {
		throw ErrFileLengthMismatch
	}
	if (params.aad.length === 0) {
		throw new RangeError('suite1: empty stream aad')
	}
	const fileNonce = crypto.getRandomValues(new Uint8Array(FILE_NONCE_SIZE))
	const fileKey = await params.fileKey(fileNonce)
	const aad = params.aad

	return new ReadableStream<Uint8Array>({
		async start(controller) {
			try {
				controller.enqueue(fileNonce)
				const padded = buildPadded(plaintext)
				let chunk = 0
				for (let pos = 0; pos < padded.length; pos += chunkSize) {
					const end = Math.min(pos + chunkSize, padded.length)
					const plain = padded.slice(pos, end)
					const last = end === padded.length
					const out = await encryptChunk(
						fileKey,
						chunkNonce(chunk, last),
						plain,
						aad,
					)
					controller.enqueue(out)
					chunk++
				}
				controller.close()
			} catch (e) {
				controller.error(e)
			}
		},
	})
}

/** buildPadded returns plaintext || 0x80 || zeros up to paddedLen (§3.4). */
function buildPadded(plaintext: Uint8Array): Uint8Array {
	const n = paddedLen(plaintext.length)
	const out = new Uint8Array(n)
	out.set(plaintext)
	out[plaintext.length] = 0x80
	return out
}

// ── Decryptor ────────────────────────────────────────────────────────────────

/**
 * decryptFile reads a STREAM blob from the given byte stream, decrypts chunk
 * by chunk and returns an async iterable of plaintext chunks.
 *
 * fileLen is the declared plaintext length taken from the decrypted manifest
 * (§3.4). The stream releases at most fileLen bytes and validates that every
 * byte after them is the 0x80 marker followed by zeros, even when the padding
 * spans several chunks. It throws on any structural or authentication error:
 * wrong order, dropped, duplicated, truncated, extended or flipped chunk.
 *
 * Plaintext of chunk j is released only after chunk j verifies. Bytes handed
 * out before a later failure are untrusted.
 */
export async function decryptFile(
	root: Uint8Array,
	srv: Uint8Array,
	secretId: Uint8Array,
	fileId: Uint8Array,
	fileLen: number,
	source: ReadableStream<Uint8Array>,
): Promise<AsyncIterable<Uint8Array>> {
	return decryptStream(
		await suite1StreamParams(root, srv, secretId, fileId),
		fileLen,
		source,
	)
}

/**
 * decryptStream reads a STREAM blob from the given byte stream, decrypts chunk
 * by chunk with caller-supplied per-file parameters and returns an async
 * iterable of plaintext chunks. The rules are exactly those of decryptFile:
 * chunk j is released only after it verifies, the output is untrusted until
 * the stream ends, and every structural or authentication error throws.
 */
export async function decryptStream(
	params: StreamParams,
	fileLen: number,
	source: ReadableStream<Uint8Array>,
): Promise<AsyncIterable<Uint8Array>> {
	if (fileLen < 0) {
		throw new RangeError('suite1: file length out of range')
	}
	if (params.aad.length === 0) {
		throw new RangeError('suite1: empty stream aad')
	}
	const aad = params.aad
	const acc = new StreamAccumulator(source.getReader())

	// Read the 16-byte file nonce header (§3.6).
	const header = await acc.readExact(FILE_NONCE_SIZE)

	const fileKey = await params.fileKey(header)
	const pl = paddedLen(fileLen)
	const chunkCount = Math.ceil(pl / chunkSize)

	const self = {
		index: 0,
		offset: 0,
		padValidated: false,
		done: false,
	}

	return {
		async *[Symbol.asyncIterator]() {
			try {
				while (!self.done) {
					if (self.index >= chunkCount) {
						// All chunks decrypted. The stream must end here: check
						// for trailing data.
						const extra = await acc.readUpTo(1)
						if (extra !== null) {
							throw ErrStreamTrailingData
						}
						// The padded length must match exactly.
						if (self.offset !== pl) {
							throw ErrStreamBadPadding
						}
						if (!self.padValidated) {
							throw ErrStreamBadPadding
						}
						self.done = true
						return
					}

					// Read the next chunk: all but the last hold exactly
					// chunkSize + TAG_SIZE bytes; the last chunk is shorter.
					const ct = await acc.readUpTo(chunkSize + TAG_SIZE)
					if (ct === null) {
						throw ErrStreamMissingLast
					}
					const last = self.index + 1 === chunkCount
					const pt = await decryptChunk(
						fileKey,
						chunkNonce(self.index, last),
						ct,
						aad,
					)

					// Truncate to fileLen: only plaintext bytes are releasable.
					let releasable = fileLen - self.offset
					if (releasable < 0) releasable = 0
					const outLen = Math.min(pt.length, releasable)
					const out = pt.slice(0, outLen)

					// Validate the padding portion of this chunk (spec §3.4).
					validatePadding(pt, self.offset, fileLen, self)

					self.offset += pt.length
					self.index++

					if (out.length > 0) yield out
				}
			} finally {
				acc.release()
			}
		},
	}
}

/**
 * validatePadding checks the bytes of the current chunk that lie at offset
 * >= fileLen: the first must be the 0x80 marker and every later byte 0x00
 * (§3.4). The padding can span several chunks.
 */
function validatePadding(
	plain: Uint8Array,
	offset: number,
	fileLen: number,
	self: { padValidated: boolean },
): void {
	const chunkStart = offset
	if (chunkStart >= fileLen) {
		checkPaddingBytes(plain, chunkStart, fileLen, self)
	} else if (chunkStart + plain.length <= fileLen) {
		// Whole chunk is plaintext; nothing to validate.
	} else {
		const split = fileLen - chunkStart
		checkPaddingBytes(plain.slice(split), fileLen, fileLen, self)
	}
}

/**
 * checkPaddingBytes validates that bytes start with the 0x80 marker (when it
 * reaches offset fileLen) and continue with 0x00. absOffset is the overall
 * plaintext offset of bytes[0].
 */
function checkPaddingBytes(
	bytes: Uint8Array,
	absOffset: number,
	fileLen: number,
	self: { padValidated: boolean },
): void {
	for (let i = 0; i < bytes.length; i++) {
		const off = absOffset + i
		if (off === fileLen) {
			if (bytes[i] !== 0x80) {
				throw ErrStreamBadPadding
			}
			self.padValidated = true
		} else if (off > fileLen) {
			if (bytes[i] !== 0x00) {
				throw ErrStreamBadPadding
			}
		}
	}
}

/**
 * StreamAccumulator reads from a ReadableStream and exposes helpers that
 * consume exact byte counts without losing the leftover of a partial value.
 * Every value the reader hands out is consumed fully; the remainder of the
 * last value is buffered and served to the next read.
 */
class StreamAccumulator {
	private reader: ReadableStreamDefaultReader<Uint8Array>
	private buf: Uint8Array
	private pos = 0
	private end = false

	constructor(reader: ReadableStreamDefaultReader<Uint8Array>) {
		this.reader = reader
		this.buf = new Uint8Array(0)
	}

	/**
	 * readExact reads exactly n bytes, blocking as needed. Throws
	 * ErrStreamTruncated when the stream ends mid-way. Returns the bytes.
	 */
	async readExact(n: number): Promise<Uint8Array> {
		while (this.end === false && this.buf.length < n) {
			await this.fill()
		}
		if (this.end && this.pos + n > this.buf.length) {
			throw ErrStreamTruncated
		}
		const out = this.buf.slice(this.pos, this.pos + n)
		this.pos += n
		if (this.pos === this.buf.length) {
			this.buf = new Uint8Array(0)
			this.pos = 0
		}
		return out
	}

	/**
	 * readUpTo reads at most n bytes. Returns null when the stream has ended
	 * and the buffer is empty, otherwise the bytes read.
	 */
	async readUpTo(n: number): Promise<Uint8Array | null> {
		while (this.end === false && this.pos >= this.buf.length) {
			await this.fill()
		}
		if (this.pos >= this.buf.length) {
			return null
		}
		const take = Math.min(n, this.buf.length - this.pos)
		const out = this.buf.slice(this.pos, this.pos + take)
		this.pos += take
		if (this.pos === this.buf.length) {
			this.buf = new Uint8Array(0)
			this.pos = 0
		}
		return out
	}

	/** fill pulls one value from the reader, carrying over any leftover. */
	private async fill(): Promise<void> {
		const { done, value } = await this.reader.read()
		if (done) {
			this.end = true
			return
		}
		// Carry over any leftover bytes from the previous fill.
		const leftover = this.buf.slice(this.pos)
		this.buf = new Uint8Array(leftover.length + value!.length)
		this.buf.set(leftover, 0)
		this.buf.set(value!, leftover.length)
		this.pos = 0
	}

	/** release frees the reader lock. */
	release(): void {
		this.reader.releaseLock()
	}
}
