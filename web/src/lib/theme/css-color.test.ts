import { describe, expect, it } from 'vite-plus/test'
import { hexFromRgb, parseCssColor, parseCssHex } from './css-color'

describe('parseCssColor', () => {
	it('reads hex in the three lengths the app stores', () => {
		expect(parseCssColor('#4e56d3')).toEqual({ r: 78, g: 86, b: 211 })
		expect(parseCssColor('#fff')).toEqual({ r: 255, g: 255, b: 255 })
		expect(parseCssHex('#4E56D3')).toBe('#4e56d3')
		expect(parseCssHex('#FFFFFF')).toBe('#ffffff')
		// The ALPHA pair is ignored: the palette only writes opaque tokens.
		expect(parseCssHex('#4e56d380')).toBe('#4e56d3')
	})

	it('reads rgb() with commas or spaces', () => {
		expect(parseCssHex('rgb(78, 86, 211)')).toBe('#4e56d3')
		expect(parseCssHex('rgb(78 86 211)')).toBe('#4e56d3')
		expect(parseCssHex('rgba(78, 86, 211, 0.4)')).toBe('#4e56d3')
	})

	it('converts the oklch brand colour', () => {
		// app.css --brand: oklch(0.52 0.19 275), the sealbox blue-violet.
		expect(parseCssHex('oklch(0.52 0.19 275)')).toBe('#4e56d3')
		// The mountable brand stylesheet of the e2e suite: a green.
		const green = parseCssColor('oklch(0.52 0.19 145)')
		expect(green).not.toBeNull()
		expect(green?.g).toBeGreaterThan(120)
		expect(green?.r).toBeLessThan(60)
	})

	it('rejects what it cannot read instead of guessing', () => {
		for (const value of [
			'',
			'  ',
			'not-a-colour',
			'#12',
			'#12345',
			'#zzzzzz',
			'hsl(275 50% 40%)',
			'color-mix(in oklch, #4e56d3 12%, transparent)',
			'var(--brand)',
			'oklch()',
		]) {
			expect(parseCssColor(value), value).toBeNull()
		}
	})

	it('round-trips every channel through hexFromRgb', () => {
		for (const value of ['#000000', '#ffffff', '#0b57d0', '#b26a00']) {
			expect(hexFromRgb(parseCssColor(value) ?? { r: 0, g: 0, b: 0 })).toBe(
				value,
			)
		}
	})
})
