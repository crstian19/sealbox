import { describe, expect, it } from 'vite-plus/test'
import { DEFAULT_INTRO, INTRO_MODES, isIntroMode, parseIntro } from './intro.ts'

describe('intro mode', () => {
	it('defaults to short', () => {
		expect(DEFAULT_INTRO).toBe('short')
	})

	it.each(INTRO_MODES)('accepts %s', (mode) => {
		expect(isIntroMode(mode)).toBe(true)
		expect(parseIntro(mode)).toBe(mode)
	})

	it.each([undefined, null, '', 'verbose', 'Full', 1, {}])(
		'falls back to short for %p',
		(value) => {
			expect(isIntroMode(value)).toBe(false)
			expect(parseIntro(value)).toBe('short')
		},
	)
})
