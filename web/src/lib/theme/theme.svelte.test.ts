import { beforeEach, describe, expect, it } from 'vitest'
import { DEFAULT_SEED, PRESETS } from './presets'
import {
	activeSeed,
	MODES,
	parseThemeChoice,
	resolvesDark,
	serializeThemeChoice,
	setThemeMode,
	setThemeSeed,
	theme,
} from './theme.svelte'

describe('theme choice', () => {
	beforeEach(() => {
		theme.seed = null
		theme.mode = 'system'
	})

	it('reads the stored choice', () => {
		expect(parseThemeChoice('{"seed":"#0B57D0","mode":"dark"}')).toEqual({
			seed: '#0b57d0',
			mode: 'dark',
		})
		expect(parseThemeChoice('{"seed":null,"mode":"light"}')).toEqual({
			seed: null,
			mode: 'light',
		})
	})

	it('falls back to the brand seed and the system on junk', () => {
		for (const raw of [
			null,
			'',
			'not json',
			'42',
			'"text"',
			'{"seed":42,"mode":"purple"}',
			'{"mode":{"nested":true}}',
		]) {
			expect(parseThemeChoice(raw), String(raw)).toEqual({
				seed: null,
				mode: 'system',
			})
		}
	})

	it('round-trips through storage', () => {
		for (const choice of [
			{ seed: null, mode: 'system' as const },
			{ seed: '#0b57d0', mode: 'dark' as const },
			{ seed: '#b26a00', mode: 'light' as const },
		]) {
			expect(parseThemeChoice(serializeThemeChoice(choice))).toEqual(choice)
		}
	})

	it('stores the seed in the lower-case hex the palette takes', () => {
		setThemeSeed('#0B57D0')
		expect(theme.seed).toBe('#0b57d0')
		setThemeSeed('oklch(0.52 0.19 275)')
		expect(theme.seed).toBe('#4e56d3')
		// An unreadable colour means "the brand colour", never a broken seed.
		setThemeSeed('chartreuse-ish')
		expect(theme.seed).toBeNull()
	})

	it('switches the mode', () => {
		for (const mode of MODES) {
			setThemeMode(mode)
			expect(theme.mode).toBe(mode)
		}
	})

	it('uses the brand seed when none is chosen', () => {
		expect(activeSeed()).toBe(DEFAULT_SEED)
		setThemeSeed(PRESETS[1]?.seed ?? DEFAULT_SEED)
		expect(activeSeed()).toBe('#0b57d0')
	})

	it('resolves light and dark without a window', () => {
		expect(resolvesDark('dark')).toBe(true)
		expect(resolvesDark('light')).toBe(false)
		expect(resolvesDark('system')).toBe(false)
	})
})
