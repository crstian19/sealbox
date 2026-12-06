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
	const len = data.length
	let i = 0
	let out = ''
	// Three bytes → four characters.
	for (; i + 2 < len; i += 3) {
		const a = data[i]!
		const b = data[i + 1]!
		const c = data[i + 2]!
		out +=
			ALPHABET[(a >> 2) & 63]! +
			ALPHABET[((a & 3) << 4) | ((b >> 4) & 15)]! +
			ALPHABET[((b & 15) << 2) | ((c >> 6) & 3)]! +
			ALPHABET[c & 63]!
	}
	// Remainder 1 or 2 bytes.
	const r = len - i
	if (r === 2) {
		out +=
			ALPHABET[(data[i]! >> 2) & 63]! +
			ALPHABET[((data[i]! & 3) << 4) | ((data[i + 1]! >> 4) & 15)]! +
			ALPHABET[(data[i + 1]! & 15) << 2]!
	} else if (r === 1) {
		out += ALPHABET[(data[i]! >> 2) & 63] + ALPHABET[(data[i]! & 3) << 4]!
	}
	return out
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
		const v = code < 128 ? DECODE_TABLE[code]! : -1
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
