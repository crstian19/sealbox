import fc from 'fast-check'
import { describe, expect, it } from 'vitest'
import { approxChars, textBytes } from './text'

describe('approxChars', () => {
	it.each([
		['plain ASCII counts one to one', 'abcd', 10, 10],
		['two-byte letters count half', 'ññññ', 10, 5],
		['an emoji is one character', '😀😀', 8, 2],
		['an empty text falls back to bytes', '', 7, 7],
	])('%s', (_, text, bytes, want) => {
		expect(approxChars(text, bytes)).toBe(want)
	})

	it('gives back every character for all the bytes of a text', () => {
		fc.assert(
			fc.property(fc.string({ minLength: 1, unit: 'binary' }), (s) => {
				expect(approxChars(s, textBytes(s))).toBe([...s].length)
			}),
		)
	})
})
