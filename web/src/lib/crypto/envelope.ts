/**
 * Suite 1 envelope: AES-256-GCM sealing and opening (spec §3.5).
 *
 * The envelope format is fixed by the spec and must never change in place:
 *
 *	envelope = version(1) || suite(1) || nonce(12) || ciphertext || tag(16)
 *	aad      = "sealbox/v1" || secret_id || version || suite || SHA-256(kdf_desc_bytes)
 *
 * Every failure mode returns a typed error that does not contain key or
 * plaintext bytes.
 */

import { ErrInvalidKDF, type KDFDesc, kdfDescBytes, validateKDF } from './keys'
import { pad, unpad } from './padding'

export { ErrInvalidKDF }

// ── Error classes ──────────────────────────────────────────────────────────

/**
 * Returned when an envelope is malformed or fails authentication. The message
 * never contains key or plaintext bytes (spec §3.5).
 */
export class ErrInvalidEnvelope extends Error {
	constructor(message = 'suite1: invalid envelope') {
		super(message)
		this.name = 'ErrInvalidEnvelope'
	}
}

// ── Constants (spec §2, §3.5) ──────────────────────────────────────────────

/** Envelope version byte (§3.5). */
export const VERSION = 0x01
/** Suite id byte for the link flow (§3.2). */
export const SUITE = 0x01
/** AES-GCM nonce size in bytes (§3.5). */
export const NONCE_SIZE = 12
/** AES-GCM tag size in bytes (§3.5). */
export const TAG_SIZE = 16
/** Link-key, root-key and envelope-key size in bytes (§2). */
export const KEY_SIZE = 32
/** Secret-id size in bytes (§2). */
export const ID_SIZE = 16
/** Fixed AAD prefix before secret_id, version, suite and KDF hash (§3.5). */
export const AAD_PREFIX = 'sealbox/v1'

// version(1) + suite(1) + nonce(12) + tag(16) = 30 bytes, no ciphertext.
const MIN_ENVELOPE_LEN = 1 + 1 + NONCE_SIZE + TAG_SIZE

const AAD_PREFIX_BYTES = new TextEncoder().encode(AAD_PREFIX)

// ── Public API ─────────────────────────────────────────────────────────────

/**
 * aad returns the additional authenticated data for the envelope (spec §3.5):
 *
 *	aad = "sealbox/v1" || secret_id || version || suite || SHA-256(kdf_desc_bytes)
 */
export async function aad(
	secretId: Uint8Array,
	desc: KDFDesc,
): Promise<Uint8Array> {
	if (secretId.length !== ID_SIZE) {
		throw new Error('suite1: invalid input length')
	}
	const descHash = new Uint8Array(
		await crypto.subtle.digest(
			'SHA-256',
			kdfDescBytes(desc) as unknown as BufferSource,
		),
	)
	const out = new Uint8Array(
		AAD_PREFIX_BYTES.length + ID_SIZE + 2 + descHash.length,
	)
	out.set(AAD_PREFIX_BYTES, 0)
	out.set(secretId, AAD_PREFIX_BYTES.length)
	out[AAD_PREFIX_BYTES.length + ID_SIZE] = VERSION
	out[AAD_PREFIX_BYTES.length + ID_SIZE + 1] = SUITE
	out.set(descHash, AAD_PREFIX_BYTES.length + ID_SIZE + 2)
	return out
}

/**
 * seal encrypts and pads plaintext into a suite 1 envelope (spec §3.5) and
 * draws a fresh random nonce from crypto.getRandomValues.
 *
 * This is the only exported sealing call: callers never choose the nonce, so
 * a nonce-reuse bug cannot reach production (§3.5).
 */
export async function seal(
	encKey: Uint8Array,
	secretId: Uint8Array,
	desc: KDFDesc,
	plaintext: Uint8Array,
): Promise<Uint8Array> {
	const nonce = crypto.getRandomValues(new Uint8Array(NONCE_SIZE))
	return sealWithNonce(encKey, secretId, desc, plaintext, nonce)
}

/**
 * sealWithNonce encrypts and pads plaintext into a suite 1 envelope with a
 * caller-provided nonce. The nonce parameter exists only so test vectors are
 * deterministic; production code must use seal, which draws the nonce itself.
 */
export async function sealWithNonce(
	encKey: Uint8Array,
	secretId: Uint8Array,
	desc: KDFDesc,
	plaintext: Uint8Array,
	nonce: Uint8Array,
): Promise<Uint8Array> {
	if (encKey.length !== KEY_SIZE) {
		throw new ErrInvalidEnvelope('suite1: invalid envelope')
	}
	if (nonce.length !== NONCE_SIZE) {
		throw new ErrInvalidEnvelope('suite1: invalid envelope')
	}
	const kdfErr = validateKDF(desc)
	if (kdfErr !== null) {
		throw new ErrInvalidKDF(kdfErr.message)
	}
	const padded = pad(plaintext)
	const aadBytes = await aad(secretId, desc)
	const key = await crypto.subtle.importKey(
		'raw',
		encKey as unknown as BufferSource,
		'AES-GCM',
		false,
		['encrypt'],
	)
	const encrypted = await crypto.subtle.encrypt(
		{
			name: 'AES-GCM',
			iv: nonce as unknown as BufferSource,
			additionalData: aadBytes as unknown as BufferSource,
		},
		key,
		padded as unknown as BufferSource,
	)
	const out = new Uint8Array(1 + 1 + NONCE_SIZE + encrypted.byteLength)
	out[0] = VERSION
	out[1] = SUITE
	out.set(nonce, 2)
	out.set(new Uint8Array(encrypted), 2 + NONCE_SIZE)
	return out
}

/**
 * open decrypts and unpads a suite 1 envelope (spec §3.5). Every failure mode
 * (wrong version, wrong suite, too short, auth failure, bad padding) returns a
 * typed error that does not contain key or plaintext bytes.
 *
 * On error no partial plaintext is returned.
 */
export async function open(
	encKey: Uint8Array,
	secretId: Uint8Array,
	desc: KDFDesc,
	envelope: Uint8Array,
): Promise<Uint8Array> {
	const kdfErr = validateKDF(desc)
	if (kdfErr !== null) {
		throw new ErrInvalidKDF(kdfErr.message)
	}
	if (envelope.length < MIN_ENVELOPE_LEN) {
		throw new ErrInvalidEnvelope(
			`suite1: invalid envelope: too short (${envelope.length} bytes, want >= ${MIN_ENVELOPE_LEN})`,
		)
	}
	if (envelope[0] !== VERSION) {
		throw new ErrInvalidEnvelope(
			`suite1: invalid envelope: version ${envelope[0]}, want ${VERSION}`,
		)
	}
	if (envelope[1] !== SUITE) {
		throw new ErrInvalidEnvelope(
			`suite1: invalid envelope: suite ${envelope[1]}, want ${SUITE}`,
		)
	}
	if (encKey.length !== KEY_SIZE) {
		throw new ErrInvalidEnvelope('suite1: invalid envelope')
	}
	const nonce = envelope.slice(2, 2 + NONCE_SIZE)
	const ciphertext = envelope.slice(2 + NONCE_SIZE)
	const aadBytes = await aad(secretId, desc)
	const key = await crypto.subtle.importKey(
		'raw',
		encKey as unknown as BufferSource,
		'AES-GCM',
		false,
		['decrypt'],
	)
	let plaintext: Uint8Array
	try {
		plaintext = new Uint8Array(
			await crypto.subtle.decrypt(
				{
					name: 'AES-GCM',
					iv: nonce as unknown as BufferSource,
					additionalData: aadBytes as unknown as BufferSource,
				},
				key,
				ciphertext as unknown as BufferSource,
			),
		)
	} catch {
		throw new ErrInvalidEnvelope(
			'suite1: invalid envelope: authentication failed',
		)
	}
	return unpad(plaintext)
}
