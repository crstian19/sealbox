/**
 * Base64url encoding without padding (RFC 4648 §5), strict decoding.
 * Mirrors Go's base64.RawURLEncoding: encode without padding; decode rejects
 * padding characters, invalid characters, impossible lengths, and
 * non-canonical trailing bits (the bits beyond the last full byte must be zero).
 */

const ALPHABET =
	'ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_'

/** Maps a char code to its 6-bit value, or -1 when the char is not base64url. */
const DECODE_TABLE = new Int8Array(128).fill(-1)
for (let i = 0; i < ALPHABET.length; i++) {
	DECODE_TABLE[ALPHABET.charCodeAt(i)] = i
}

/** Encode bytes to base64url without padding. */
export function encode(data: Uint8Array): string {
	// Standard base64 with the URL-safe alphabet and the padding stripped is
	// byte-identical to unpadded URL-safe encoding (RFC 4648 §5): '=' only
	// ever appears at the end, and '+' and '/' are the only characters the
	// alphabet swaps.
	let binary = ''
	for (const byte of data) binary += String.fromCharCode(byte)
	return btoa(binary)
		.replaceAll('+', '-')
		.replaceAll('/', '_')
		.replace(/=+$/, '')
}

/**
 * Decode base64url without padding, strictly.
 * Throws an error whose name is `b64uDecodeError` on any violation:
 * padding char, invalid char, impossible length, non-canonical trailing bits.
 */
export function decode(s: string): Uint8Array {
	const len = s.length
	if (len === 0) return new Uint8Array(0)
	if (len % 4 === 1) {
		const err = new Error('b64u: invalid length')
		err.name = 'b64uDecodeError'
		throw err
	}
	if (s.includes('=')) {
		const err = new Error('b64u: padding not allowed')
		err.name = 'b64uDecodeError'
		throw err
	}
	const out = new Uint8Array((len * 3) >> 2)
	let buf = 0
	let bits = 0
	let j = 0
	for (let i = 0; i < len; i++) {
		const code = s.charCodeAt(i)
		// Every code below 128 indexes inside the 128-entry table; the ?? is
		// only there to keep the strict index type honest.
		const v = code < 128 ? (DECODE_TABLE[code] ?? -1) : -1
		if (v === -1) {
			const err = new Error('b64u: invalid character')
			err.name = 'b64uDecodeError'
			throw err
		}
		buf = (buf << 6) | v
		bits += 6
		if (bits >= 8) {
			bits -= 8
			out[j++] = (buf >> bits) & 0xff
		}
	}
	// Strict: trailing bits must be zero.
	if (bits > 0 && (buf & ((1 << bits) - 1)) !== 0) {
		const err = new Error('b64u: non-canonical trailing bits')
		err.name = 'b64uDecodeError'
		throw err
	}
	return out
}
