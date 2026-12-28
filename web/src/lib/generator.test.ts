/**
 * Property tests for the value generator.
 *
 * The rules that must hold for every input: a password is exactly as long as
 * asked and every character comes from the alphabet the toggles pick; a
 * passphrase is as many words as asked, all of them from the bundled list,
 * joined by the separator; an API key carries 32 bytes in the chosen encoding.
 *
 * randomness: the draws are tested from both sides. A chi-square bound says
 * the real CSPRNG path spreads a small alphabet evenly, and a walking byte
 * source proves the sampler drops the uneven tail of the byte space instead of
 * folding it back with a modulo, which is what would bias a tiny alphabet.
 */

import * as fc from 'fast-check'
import { describe, expect, it } from 'vite-plus/test'

import {
	API_KEY_BYTES,
	clampPasswordLength,
	clampWords,
	generateApiKey,
	generatePassphrase,
	generatePassword,
	isSeparator,
	PASSWORD_DEFAULT,
	PASSWORD_MAX,
	PASSWORD_MIN,
	SEPARATORS,
	uniformIndex,
	WORDS_DEFAULT,
	WORDS_MAX,
	WORDS_MIN,
} from './generator.ts'
import { WORDS } from './wordlist.ts'

/** LETTERS_AND_DIGITS is the alphabet a password without symbols draws from. */
const LETTERS_AND_DIGITS =
	'abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789'
/** SYMBOLS mirrors the module's symbol set. */
const SYMBOLS = '!@#$%^&*()-_=+[]{}:;,.?/'

/** alphabetOf joins the characters one password may use. */
function alphabetOf(symbols: boolean): string {
	return LETTERS_AND_DIGITS + (symbols ? SYMBOLS : '')
}

describe('wordlist', () => {
	it('keeps every word unique, lowercase and free of separators', () => {
		expect(WORDS).toHaveLength(1295)
		expect(new Set(WORDS).size).toBe(WORDS.length)
		const odd = WORDS.filter((w) => !/^[a-z]{3,5}$/.test(w))
		expect(odd).toEqual([])
	})
})

describe('password', () => {
	it('is exactly the requested length, drawn only from the chosen alphabet', async () => {
		await fc.assert(
			fc.property(
				fc.integer({ min: PASSWORD_MIN, max: PASSWORD_MAX }),
				fc.boolean(),
				(length, symbols) => {
					const out = generatePassword({ length, symbols })
					expect(out).toHaveLength(length)
					const alphabet = alphabetOf(symbols)
					const outside = [...out].filter((ch) => !alphabet.includes(ch))
					expect(outside).toEqual([])
					// The complement must stay empty too: a symbol never shows up
					// when the toggle is off.
					if (!symbols) {
						expect([...out].filter((ch) => SYMBOLS.includes(ch))).toEqual([])
					}
				},
			),
		)
	})

	it('clamps a length outside the bounds instead of trusting it', async () => {
		await fc.assert(
			fc.property(fc.integer({ min: -500, max: 500 }), (length) => {
				const out = generatePassword({ length, symbols: true })
				expect(out.length).toBeGreaterThanOrEqual(PASSWORD_MIN)
				expect(out.length).toBeLessThanOrEqual(PASSWORD_MAX)
			}),
		)
		expect(clampPasswordLength(Number.NaN)).toBe(PASSWORD_DEFAULT)
		expect(clampPasswordLength(1)).toBe(PASSWORD_MIN)
		expect(clampPasswordLength(1000)).toBe(PASSWORD_MAX)
		expect(clampPasswordLength(24.4)).toBe(24)
	})

	it('never repeats a value', () => {
		const seen = new Set<string>()
		for (let i = 0; i < 200; i++) {
			seen.add(generatePassword({ length: PASSWORD_DEFAULT, symbols: true }))
		}
		expect(seen.size).toBe(200)
	})
})

describe('passphrase', () => {
	it('is as many listed words as asked, joined by the separator', async () => {
		await fc.assert(
			fc.property(
				fc.constantFrom(...SEPARATORS),
				fc.integer({ min: WORDS_MIN, max: WORDS_MAX }),
				(separator, words) => {
					const out = generatePassphrase({ words, separator })
					const parts = out.split(separator)
					expect(parts).toHaveLength(words)
					const unknown = parts.filter((w) => !WORDS.includes(w))
					expect(unknown).toEqual([])
				},
			),
		)
	})

	it('falls back to a dash when the separator is unknown', async () => {
		await fc.assert(
			fc.property(
				fc.string().filter((s) => !isSeparator(s)),
				fc.integer({ min: WORDS_MIN, max: WORDS_MAX }),
				(separator, words) => {
					const out = generatePassphrase({ words, separator })
					expect(out.split('-')).toHaveLength(words)
				},
			),
		)
	})

	it('clamps a word count outside the bounds', () => {
		expect(clampWords(Number.NaN)).toBe(WORDS_DEFAULT)
		expect(clampWords(-3)).toBe(WORDS_MIN)
		expect(clampWords(999)).toBe(WORDS_MAX)
		for (const words of [-3, 0, 99]) {
			expect(
				generatePassphrase({ words, separator: '-' }).split('-'),
			).toHaveLength(clampWords(words))
		}
	})
})

describe('api key', () => {
	it('writes 32 bytes as base64url or hex', async () => {
		await fc.assert(
			fc.property(fc.constantFrom('base64url', 'hex' as const), (format) => {
				const out = generateApiKey(format)
				if (format === 'hex') {
					expect(out).toMatch(/^[0-9a-f]{64}$/)
					return
				}
				expect(out).toMatch(/^[A-Za-z0-9_-]{43}$/)
				// 32 bytes is 43 base64url characters without padding.
				expect(out).toHaveLength(Math.ceil((API_KEY_BYTES * 4) / 3))
			}),
		)
	})

	it('never repeats a key', () => {
		const seen = new Set<string>()
		for (let i = 0; i < 200; i++) seen.add(generateApiKey('base64url'))
		expect(seen.size).toBe(200)
	})
})

describe('uniformIndex', () => {
	/** walks returns a byte source that hands out 0, 1, 2 … wrapping at 256. */
	function walks(): (n: number) => Uint8Array {
		let next = 0
		return (n: number) => {
			const out = new Uint8Array(n)
			for (let i = 0; i < n; i++) out[i] = next++ & 0xff
			return out
		}
	}

	it('spreads a walking byte source evenly for every size a byte covers', async () => {
		await fc.assert(
			fc.property(fc.integer({ min: 2, max: 256 }), (size) => {
				const source = walks()
				// One full walk holds 256 values; the ones at or above the last
				// full group are dropped, so limit values survive.
				const limit = 256 - (256 % size)
				const counts = new Map<number, number>()
				for (let i = 0; i < limit; i++) {
					const value = uniformIndex(size, source)
					expect(value).toBeGreaterThanOrEqual(0)
					expect(value).toBeLessThan(size)
					counts.set(value, (counts.get(value) ?? 0) + 1)
				}
				// Every index appears exactly limit/size times: no index is
				// favoured, which a modulo over the whole byte space cannot do.
				expect(counts.size).toBe(size)
				expect(new Set(counts.values())).toEqual(new Set([limit / size]))
			}),
		)
	})

	it('leaves out the tail instead of folding it back over the alphabet', () => {
		// Three values over 256 bytes: 255 fit evenly, and 255 itself is the
		// tail. A modulo would fold it onto 0 and let 0 win 86 times.
		const source = walks()
		const counts = [0, 0, 0]
		for (let i = 0; i < 255; i++) {
			const value = uniformIndex(3, source)
			counts[value] = (counts[value] ?? 0) + 1
		}
		expect(counts).toEqual([85, 85, 85])
	})

	it('uses both bytes for a size a byte cannot cover', () => {
		// Size 257 is 255 full groups of 257 over two bytes, one short: 65535
		// has no group, so a draw that lands there must be skipped instead of
		// folded back onto 0.
		const sequence = [0xff, 0xff, 0x00, 0x00]
		let i = 0
		const source = (n: number) => {
			const out = new Uint8Array(n)
			for (let k = 0; k < n; k++) out[k] = sequence[i++] ?? 0
			return out
		}
		expect(uniformIndex(257, source)).toBe(0)
	})

	it('draws from the whole two-byte space above 256', async () => {
		await fc.assert(
			fc.property(
				fc.integer({ min: 257, max: 65536 }),
				fc.array(fc.integer({ min: 0, max: 255 }), {
					minLength: 8,
					maxLength: 32,
				}),
				(size, bytes) => {
					// The source ends in zeros, which every size accepts. Repeating
					// the bytes instead would never end when all of them fall in
					// the rejected tail, and a synchronous loop outlives the test
					// timeout.
					let i = 0
					const source = (n: number) => {
						const out = new Uint8Array(n)
						for (let k = 0; k < n; k++) out[k] = bytes[i++] ?? 0
						return out
					}
					const value = uniformIndex(size, source)
					expect(value).toBeGreaterThanOrEqual(0)
					expect(value).toBeLessThan(size)
				},
			),
			// Every draw lands on 65535, the one value size 257 rejects.
			{ examples: [[257, Array.from({ length: 8 }, () => 255)]] },
		)
	})

	it('holds every value of a small alphabet within a chi-square bound', () => {
		// Six values are 2000 draws each; the bound is the 1e-6 tail of a
		// chi-square with five degrees of freedom. A biased source would blow
		// past it, and a correct one fails it about once in a million runs.
		const draws = 12_000
		const size = 6
		const counts = Array.from({ length: size }, () => 0)
		for (let i = 0; i < draws; i++) {
			const value = uniformIndex(size)
			counts[value] = (counts[value] ?? 0) + 1
		}
		const expected = draws / size
		const chi2 = counts.reduce(
			(sum, observed) => sum + (observed - expected) ** 2 / expected,
			0,
		)
		expect(chi2).toBeLessThan(36)
	})

	it('refuses a size it cannot draw from', () => {
		expect(() => uniformIndex(0)).toThrow(RangeError)
		expect(() => uniformIndex(-1)).toThrow(RangeError)
		expect(() => uniformIndex(65_537)).toThrow(RangeError)
		expect(() => uniformIndex(2.5)).toThrow(RangeError)
	})
})
