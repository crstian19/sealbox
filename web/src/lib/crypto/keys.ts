/**
 * Suite 1 key schedule (spec §3.3) via WebCrypto HKDF-SHA256 and Argon2id
 * (hash-wasm, the only non-WebCrypto dependency, used for Argon2id only).
 */

import { argon2id } from 'hash-wasm'

// ── Errors ───────────────────────────────────────────────────────────────────

/** Returned when an input has the wrong size. */
export const ErrInvalidLength = new Error('suite1: invalid input length')

/**
 * Returned when a KDF description is outside the accepted range (§3.3).
 * envelope.ts imports this so both paths share one identity.
 */
export class ErrInvalidKDF extends Error {
	constructor(message = 'suite1: invalid KDF parameters') {
		super(message)
		this.name = 'ErrInvalidKDF'
	}
}

// ── HKDF info labels (§3.3) ────────────────────────────────────────────────

const INFO_LOOKUP = 'sealbox/v1/lookup'
const INFO_ROOT = 'sealbox/v1/root'
const INFO_READ = 'sealbox/v1/read'
const INFO_ENC = 'sealbox/v1/enc'
const INFO_FILE = 'sealbox/v1/file'

// ── Constants (§2) ─────────────────────────────────────────────────────────

const KEY_SIZE = 32
const ID_SIZE = 16
const SALT_SIZE = 16

// KDF validation bounds (spec §3.3)
const MIN_MEMORY_KIB = 19 * 1024 // 19 MiB
const MAX_MEMORY_KIB = 256 * 1024 // 256 MiB
const MIN_TIME = 2
const MAX_TIME = 10

// ── KDF description (§3.5) ─────────────────────────────────────────────────

/**
 * KDF description for Argon2id password derivation (§3.5).
 * The zero value means "no password".
 */
export interface KDFDesc {
	MemoryKiB?: number
	Time?: number
	Threads?: number
	Salt?: Uint8Array
}

/**
 * kdfDescBytes returns the encoded KDF description for wire use:
 *   "argon2id" || u32be(m_kib) || u32be(t) || u32be(p) || salt
 * when a password is set, or the literal "none" when the zero value.
 */
export function kdfDescBytes(d: KDFDesc): Uint8Array {
	if (!kdfDescSet(d)) {
		return new TextEncoder().encode('none')
	}
	const salt = d.Salt ?? new Uint8Array(0)
	const m = d.MemoryKiB ?? 0
	const t = d.Time ?? 0
	const p = d.Threads ?? 0
	const out = new Uint8Array(8 + 12 + salt.length)
	out[0] = 0x61
	out[1] = 0x72
	out[2] = 0x67
	out[3] = 0x6f
	out[4] = 0x6e
	out[5] = 0x32
	out[6] = 0x69
	out[7] = 0x64
	out[8] = (m >>> 24) & 0xff
	out[9] = (m >>> 16) & 0xff
	out[10] = (m >>> 8) & 0xff
	out[11] = m & 0xff
	out[12] = (t >>> 24) & 0xff
	out[13] = (t >>> 16) & 0xff
	out[14] = (t >>> 8) & 0xff
	out[15] = t & 0xff
	out[16] = (p >>> 24) & 0xff
	out[17] = (p >>> 16) & 0xff
	out[18] = (p >>> 8) & 0xff
	out[19] = p & 0xff
	out.set(salt, 20)
	return out
}

/** kdfDescSet reports whether a password is set. */
export function kdfDescSet(d: KDFDesc): boolean {
	return (
		(d.MemoryKiB ?? 0) !== 0 ||
		(d.Time ?? 0) !== 0 ||
		(d.Threads ?? 0) !== 0 ||
		(d.Salt?.length ?? 0) !== 0
	)
}

/** Default Argon2id parameters per §3.3: m = 64 MiB, t = 3, p = 1. */
export function defaultKDF(salt: Uint8Array): KDFDesc {
	return { MemoryKiB: 65536, Time: 3, Threads: 1, Salt: salt }
}

/**
 * validateKDF checks a KDFDesc against spec §3.3 bounds:
 * m ∈ [19 MiB, 256 MiB], t ∈ [2, 10], p = 1 and a 16-byte salt.
 * Returns null when valid, an ErrInvalidKDF otherwise.
 */
export function validateKDF(d: KDFDesc): ErrInvalidKDF | null {
	if (!kdfDescSet(d)) {
		return null
	}
	const m = d.MemoryKiB ?? 0
	if (m < MIN_MEMORY_KIB || m > MAX_MEMORY_KIB) {
		return new ErrInvalidKDF(
			`suite1: invalid KDF parameters: memory ${m} KiB outside [${MIN_MEMORY_KIB}, ${MAX_MEMORY_KIB}]`,
		)
	}
	const t = d.Time ?? 0
	if (t < MIN_TIME || t > MAX_TIME) {
		return new ErrInvalidKDF(
			`suite1: invalid KDF parameters: time ${t} outside [${MIN_TIME}, ${MAX_TIME}]`,
		)
	}
	const p = d.Threads ?? 0
	if (p !== 1) {
		return new ErrInvalidKDF(
			`suite1: invalid KDF parameters: threads ${p} must be 1`,
		)
	}
	const salt = d.Salt ?? new Uint8Array(0)
	if (salt.length !== SALT_SIZE) {
		return new ErrInvalidKDF(
			`suite1: invalid KDF parameters: salt ${salt.length} bytes, want ${SALT_SIZE}`,
		)
	}
	return null
}

// ── HKDF derivation (§3.3) ─────────────────────────────────────────────────

/**
 * derive runs one full HKDF-SHA256 call and returns KEY_SIZE bytes.
 * Maps 1:1 to Go's hkdf.Key(sha256.New, ikm, salt, info, 32).
 * salt must be a Uint8Array (empty for no-salt; WebCrypto rejects null).
 * info must be a Uint8Array (raw bytes, never decoded as text).
 */
async function derive(
	ikm: Uint8Array,
	salt: Uint8Array,
	info: Uint8Array,
): Promise<Uint8Array> {
	const key = await crypto.subtle.importKey(
		'raw',
		ikm as BufferSource,
		'HKDF',
		false,
		['deriveBits'],
	)
	const bits = await crypto.subtle.deriveBits(
		{
			name: 'HKDF',
			hash: 'SHA-256',
			salt: salt as BufferSource,
			info: info as BufferSource,
		},
		key,
		KEY_SIZE * 8,
	)
	return new Uint8Array(bits)
}

// ── Individual derivations (§3.3) ──────────────────────────────────────────

/**
 * lookupToken = HKDF(ikm = K, salt = secret_id, info = "sealbox/v1/lookup", 32)
 * The token depends only on K, so it unlocks the public metadata (§3.3).
 */
export async function lookupToken(
	k: Uint8Array,
	secretId: Uint8Array,
): Promise<Uint8Array> {
	if (k.length !== KEY_SIZE || secretId.length !== ID_SIZE) {
		throw ErrInvalidLength
	}
	return derive(k, secretId, new TextEncoder().encode(INFO_LOOKUP))
}

/**
 * root = HKDF(ikm = K || pw, salt = secret_id, info = "sealbox/v1/root", 32)
 * pw is the 32-byte password key (empty when no password is set).
 */
export async function root(
	k: Uint8Array,
	pw: Uint8Array,
	secretId: Uint8Array,
): Promise<Uint8Array> {
	if (k.length !== KEY_SIZE || secretId.length !== ID_SIZE) {
		throw ErrInvalidLength
	}
	if (pw.length !== 0 && pw.length !== KEY_SIZE) {
		throw ErrInvalidLength
	}
	const ikm = new Uint8Array(KEY_SIZE + pw.length)
	ikm.set(k)
	ikm.set(pw, KEY_SIZE)
	return derive(ikm, secretId, new TextEncoder().encode(INFO_ROOT))
}

/** readToken = HKDF(ikm = root, salt = "", info = "sealbox/v1/read", 32) (§3.3). */
export async function readToken(rootKey: Uint8Array): Promise<Uint8Array> {
	if (rootKey.length !== KEY_SIZE) {
		throw ErrInvalidLength
	}
	return derive(rootKey, new Uint8Array(0), new TextEncoder().encode(INFO_READ))
}

/** encKey = HKDF(ikm = root, salt = "", info = "sealbox/v1/enc", 32) (§3.3). */
export async function encKey(rootKey: Uint8Array): Promise<Uint8Array> {
	if (rootKey.length !== KEY_SIZE) {
		throw ErrInvalidLength
	}
	return derive(rootKey, new Uint8Array(0), new TextEncoder().encode(INFO_ENC))
}

/**
 * fileKey = HKDF(ikm = root || srv, salt = file_nonce,
 *   info = "sealbox/v1/file" || file_id, 32) (§3.3).
 * info must be built as raw bytes, never by decoding fileId as text.
 */
export async function fileKey(
	rootKey: Uint8Array,
	srv: Uint8Array,
	fileNonce: Uint8Array,
	fileId: Uint8Array,
): Promise<Uint8Array> {
	if (rootKey.length !== KEY_SIZE || srv.length !== KEY_SIZE) {
		throw ErrInvalidLength
	}
	if (fileNonce.length !== ID_SIZE || fileId.length !== ID_SIZE) {
		throw ErrInvalidLength
	}
	const ikm = new Uint8Array(KEY_SIZE + srv.length)
	ikm.set(rootKey)
	ikm.set(srv, KEY_SIZE)
	// info = "sealbox/v1/file" || fileId (raw bytes, never decoded as text)
	const info = new Uint8Array(INFO_FILE.length + fileId.length)
	new TextEncoder().encodeInto(INFO_FILE, info)
	info.set(fileId, INFO_FILE.length)
	return derive(ikm, fileNonce, info)
}

// ── Argon2id password key (§3.3) ───────────────────────────────────────────

/**
 * passwordKey derives the 32-byte password key with Argon2id (§3.3).
 * WebCrypto has no Argon2, so this uses hash-wasm.
 * The KDF desc must already be validated before calling.
 */
export async function passwordKey(
	password: Uint8Array,
	d: KDFDesc,
): Promise<Uint8Array> {
	const err = validateKDF(d)
	if (err !== null) {
		throw err
	}
	const salt = d.Salt ?? new Uint8Array(0)
	const result = await argon2id({
		password,
		salt,
		parallelism: d.Threads ?? 1,
		iterations: d.Time ?? 0,
		memorySize: d.MemoryKiB ?? 0,
		hashLength: KEY_SIZE,
		outputType: 'binary',
	})
	return result as Uint8Array
}

// ── Token hash (§3.3) ──────────────────────────────────────────────────────

/**
 * tokenHash returns the SHA-256 of a token, the value the server stores (§3.3).
 */
export async function tokenHash(token: Uint8Array): Promise<Uint8Array> {
	return new Uint8Array(
		await crypto.subtle.digest('SHA-256', token as BufferSource),
	)
}

// ── Keys container (§3.3) ──────────────────────────────────────────────────

/** All keys derived from one link key for one secret (§3.3). */
export interface Keys {
	lookupToken: Uint8Array
	readToken: Uint8Array
	encKey: Uint8Array
	root: Uint8Array
}

// ── Full key schedule (§3.3) ───────────────────────────────────────────────

/**
 * deriveKeys runs the whole key schedule (§3.3) and keeps the password and
 * its KDF description together: a set description requires a non-empty
 * password, an unset one requires an empty password. The description is
 * validated before any expensive work.
 * Mirrors Go's DeriveKeys exactly.
 */
export async function deriveKeys(
	k: Uint8Array,
	secretId: Uint8Array,
	password: Uint8Array,
	desc: KDFDesc,
): Promise<Keys> {
	const err = validateKDF(desc)
	if (err !== null) {
		throw err
	}
	const set = kdfDescSet(desc)
	if (set && password.length === 0) {
		throw new Error('suite1: password required for KDF description')
	}
	if (!set && password.length !== 0) {
		throw new Error('suite1: empty password requires an unset KDF description')
	}
	let pwKey: Uint8Array = new Uint8Array(0)
	if (set) {
		pwKey = (await passwordKey(password, desc)) as Uint8Array
	}
	const lookup = await lookupToken(k, secretId)
	const rootKey = await root(k, pwKey, secretId)
	const read = await readToken(rootKey)
	const ek = await encKey(rootKey)
	return { lookupToken: lookup, readToken: read, encKey: ek, root: rootKey }
}
