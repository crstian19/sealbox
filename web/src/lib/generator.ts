/**
 * The value generator behind the "Generate" control: passwords, passphrases
 * and API keys, drawn in this page from the platform CSPRNG. Nothing here
 * talks to the network; a generated value only leaves the browser if the user
 * creates the link with it.
 *
 * Every draw goes through uniformIndex, which uses rejection sampling: the
 * tail of the byte space that would make the last group short is dropped
 * instead of folded back with a modulo, so no value of the alphabet is more
 * likely than another.
 */

import { encode as b64uEncode } from './crypto/b64u.ts'
import { WORDS } from './wordlist.ts'

/** Kind is the family of value the control offers. */
export type Kind = 'password' | 'passphrase' | 'apiKey'

/** ApiKeyFormat is how a 32-byte key is written out. */
export type ApiKeyFormat = 'base64url' | 'hex'

/** The bounds the control enforces, and the defaults it starts from. */
export const PASSWORD_MIN = 12
export const PASSWORD_MAX = 64
export const PASSWORD_DEFAULT = 24
export const WORDS_MIN = 4
export const WORDS_MAX = 10
export const WORDS_DEFAULT = 6
export const API_KEY_BYTES = 32

const LOWER = 'abcdefghijklmnopqrstuvwxyz'
const UPPER = 'ABCDEFGHIJKLMNOPQRSTUVWXYZ'
const DIGITS = '0123456789'
/** Symbols that survive a shell, a URL query and a YAML scalar unquoted. */
const SYMBOLS = '!@#$%^&*()-_=+[]{}:;,.?/'

/** SEPARATORS are the joins a passphrase offers. None appears in a word. */
export const SEPARATORS = ['-', ' ', '.', '_'] as const

/** Separator is one of the passphrase joins. */
export type Separator = (typeof SEPARATORS)[number]

/** randomBytes fills n bytes from the platform CSPRNG. */
function randomBytes(n: number): Uint8Array {
	const out = new Uint8Array(n)
	crypto.getRandomValues(out)
	return out
}

/**
 * uniformIndex returns an integer in [0, size) where every value has exactly
 * the same chance.
 *
 * A byte holds 256 values, and 256 does not divide evenly into most sizes: the
 * values at or above the last full group are drawn again instead of being
 * folded back with a modulo, which would hand the low values an extra share.
 * `source` must return at least `width` bytes; it is injectable so a test can
 * walk the byte space on purpose.
 */
export function uniformIndex(
	size: number,
	source: (n: number) => Uint8Array = randomBytes,
): number {
	if (!Number.isInteger(size) || size < 1 || size > 65536) {
		throw new RangeError(`uniformIndex: size out of range: ${size}`)
	}
	// One byte covers 256 values; two cover 65,536.
	const width = size <= 256 ? 1 : 2
	const space = 256 ** width
	const limit = space - (space % size)
	for (;;) {
		const bytes = source(width)
		let value = 0
		for (let k = 0; k < width; k++) value = value * 256 + (bytes[k] ?? 0)
		if (value < limit) return value % size
	}
}

/** clampPasswordLength keeps a typed or stored length inside the bounds. */
export function clampPasswordLength(n: number): number {
	if (!Number.isFinite(n)) return PASSWORD_DEFAULT
	return Math.min(PASSWORD_MAX, Math.max(PASSWORD_MIN, Math.round(n)))
}

/** clampWords keeps a typed or stored word count inside the bounds. */
export function clampWords(n: number): number {
	if (!Number.isFinite(n)) return WORDS_DEFAULT
	return Math.min(WORDS_MAX, Math.max(WORDS_MIN, Math.round(n)))
}

/** isSeparator reports whether s is one of the offered joins. */
export function isSeparator(s: string): s is Separator {
	return (SEPARATORS as readonly string[]).includes(s)
}

/** drawFrom returns one character of alphabet, uniformly. */
function drawFrom(alphabet: string): string {
	return alphabet[uniformIndex(alphabet.length)] ?? ''
}

/**
 * generatePassword returns `length` characters from letters, digits and, when
 * the toggle is on, symbols. Every position is an independent uniform draw.
 */
export function generatePassword(opts: {
	length: number
	symbols: boolean
}): string {
	const length = clampPasswordLength(opts.length)
	const alphabet = LOWER + UPPER + DIGITS + (opts.symbols ? SYMBOLS : '')
	let out = ''
	for (let i = 0; i < length; i++) out += drawFrom(alphabet)
	return out
}

/**
 * generatePassphrase returns `words` distinct-position words from the bundled
 * list, joined by `separator`.
 */
export function generatePassphrase(opts: {
	words: number
	separator: string
}): string {
	const count = clampWords(opts.words)
	const separator = isSeparator(opts.separator) ? opts.separator : '-'
	const parts: string[] = []
	for (let i = 0; i < count; i++) {
		parts.push(WORDS[uniformIndex(WORDS.length)] ?? '')
	}
	return parts.join(separator)
}

/** toHex writes bytes as lowercase hex, two characters each. */
function toHex(bytes: Uint8Array): string {
	let out = ''
	for (const b of bytes) out += b.toString(16).padStart(2, '0')
	return out
}

/**
 * generateApiKey returns API_KEY_BYTES random bytes as base64url (43
 * characters, no padding) or as lowercase hex (64 characters).
 */
export function generateApiKey(format: ApiKeyFormat): string {
	const bytes = randomBytes(API_KEY_BYTES)
	return format === 'hex' ? toHex(bytes) : b64uEncode(bytes)
}
