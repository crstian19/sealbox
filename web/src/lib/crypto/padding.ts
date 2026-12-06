/**
 * Padmé padding for suite 1 payloads (spec §3.4).
 *
 * Append 0x80, then 0x00 bytes up to:
 *   padded_len(n) = max(256, Padmé(n + 1))
 *
 * Decryption checks strictly: the last non-zero byte must be 0x80 and every
 * byte after it must be 0x00, and the unpadded length must produce the given
 * total via paddedLen.
 */

/** Returned when payload padding is malformed (spec §3.4). */
export const ErrInvalidPadding = new Error('suite1: invalid padding')

/**
 * maxPayloadLen bounds the payload length that paddedLen accepts, so the
 * arithmetic cannot overflow. It is deliberately below 2^31 so the bound and
 * every derived length fit a 32-bit int, and far above every limit in §9.
 */
const MAX_PAYLOAD_LEN = 1 << 30 // 1 GiB of payload

/**
 * padme returns the Padmé bucket for l >= 1
 * (https://petsymposium.org/2019/files/papers/issue4/popets-2019-0056.pdf).
 *
 * Callers are bounded by MAX_PAYLOAD_LEN, so the bit manipulation stays
 * within 32-bit range. Go uses bits.Len64; here 32 - clz32 covers the bound.
 */
export function padme(l: number): number {
	const bitsLen = (x: number) => 32 - Math.clz32(x)
	const e = bitsLen(l) - 1 // floor(log2(l))
	const s = bitsLen(e) // floor(log2(e)) + 1, s = 0 when e = 0
	const lastBits = e - s // E - S
	const mask = lastBits >= 0 ? (1 << lastBits) - 1 : 0
	return (l + mask) & ~mask
}

/**
 * paddedLen returns the padded length of a payload of n bytes:
 * max(256, Padmé(n + 1)) (§3.4). n + 1 avoids the zero-length case, which
 * the 256-byte floor covers anyway.
 *
 * Throws a RangeError when n is outside [0, MAX_PAYLOAD_LEN] or the padded
 * length would overflow the bound.
 */
export function paddedLen(n: number): number {
	if (!Number.isInteger(n) || n < 0 || n > MAX_PAYLOAD_LEN) {
		throw new RangeError('suite1: payload length out of range')
	}
	const p = padme(n + 1)
	const padded = Math.max(p, 256)
	if (padded > MAX_PAYLOAD_LEN + 256) {
		throw new RangeError('suite1: padded length out of range')
	}
	return padded
}

/** pad appends the 0x80 marker and zero bytes up to paddedLen(len(p)) (§3.4). */
export function pad(p: Uint8Array): Uint8Array {
	const n = paddedLen(p.length)
	const out = new Uint8Array(n)
	out.set(p)
	out[p.length] = 0x80
	return out
}

/**
 * unpad removes the padding strictly: the last non-zero byte must be 0x80
 * and every byte after it must be 0x00, and the length must match
 * paddedLen of the unpadded payload (§3.4).
 *
 * Throws ErrInvalidPadding on any violation.
 */
export function unpad(b: Uint8Array): Uint8Array {
	if (b.length === 0) {
		throw ErrInvalidPadding
	}
	let i = b.length - 1
	while (i >= 0 && b[i] === 0x00) {
		i--
	}
	if (i < 0 || b[i] !== 0x80) {
		throw ErrInvalidPadding
	}
	const payload = b.slice(0, i)
	if (paddedLen(payload.length) !== b.length) {
		throw ErrInvalidPadding
	}
	return payload
}
