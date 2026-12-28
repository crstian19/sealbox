import * as fc from 'fast-check'
import { afterEach, describe, expect, it, vi } from 'vite-plus/test'
import { i18n } from './i18n.svelte'
import { approxChars, shortcutKeys, textBytes } from './text'

afterEach(() => {
	vi.unstubAllGlobals()
	i18n.lang = 'en'
})

describe('shortcutKeys', () => {
	it('names Strg on a German keyboard and Ctrl elsewhere', () => {
		vi.stubGlobal('navigator', { platform: 'Linux x86_64' })
		expect(shortcutKeys()).toBe('Ctrl Enter')
		i18n.lang = 'de'
		expect(shortcutKeys()).toBe('Strg Enter')
	})

	it('keeps Cmd on a Mac in German too', () => {
		vi.stubGlobal('navigator', { platform: 'MacIntel' })
		i18n.lang = 'de'
		expect(shortcutKeys()).toBe('⌘ Enter')
	})
})

describe('approxChars', () => {
	it.each([
		['plain ASCII counts one to one', 'abcd', 10, 10],
		['two-byte letters count half', 'ññññ', 10, 5],
		['an emoji is one character', '😀😀', 8, 2],
		['an empty text falls back to bytes', '', 7, 7],
	])('%s', (_, text, bytes, want) => {
		expect(approxChars(text, bytes)).toBe(want)
	})

	it('gives back every character for all the bytes of a text', async () => {
		await fc.assert(
			fc.property(fc.string({ minLength: 1, unit: 'binary' }), (s) => {
				expect(approxChars(s, textBytes(s))).toBe([...s].length)
			}),
		)
	})
})
