import { beforeEach, describe, expect, it, vi } from 'vitest'
import {
	BRAND_PRESET_SEEDS,
	BRAND_PRESETS,
	DEFAULT_SEED,
	PRESETS,
} from './presets'
import {
	activeSeed,
	MODES,
	painted,
	parseThemeChoice,
	resolvesDark,
	schemeForSeed,
	serializeThemeChoice,
	setThemeMode,
	setThemePreset,
	setThemeSeed,
	setThemeStyle,
	theme,
} from './theme.svelte'

describe('theme choice', () => {
	beforeEach(() => {
		theme.seed = null
		theme.mode = 'system'
		theme.style = 'neutral'
	})

	it('reads the stored choice', () => {
		expect(
			parseThemeChoice('{"seed":"#0B57D0","mode":"dark","style":"material"}'),
		).toEqual({
			seed: '#0b57d0',
			mode: 'dark',
			style: 'material',
		})
		expect(parseThemeChoice('{"seed":null,"mode":"light"}')).toEqual({
			seed: null,
			mode: 'light',
			style: 'neutral',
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
				style: 'neutral',
			})
		}
	})

	it('round-trips through storage', () => {
		for (const choice of [
			{ seed: null, mode: 'system' as const, style: 'neutral' as const },
			{ seed: '#0b57d0', mode: 'dark' as const, style: 'material' as const },
			{ seed: '#b26a00', mode: 'light' as const, style: 'neutral' as const },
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

	it('uses the brand seed when the brand swatch is chosen', () => {
		expect(activeSeed()).toBe(DEFAULT_SEED)
		const blue = PRESETS.find((preset) => preset.id === 'blue')
		setThemeSeed(blue?.seed ?? DEFAULT_SEED)
		expect(activeSeed()).toBe('#0b57d0')
		expect(schemeForSeed('#0b57d0')).toBe('tonal')
	})

	it('sets each brand preset seed with the faithful scheme', () => {
		for (const preset of BRAND_PRESETS) {
			setThemePreset(preset)
			expect(theme.seed).toBe(BRAND_PRESET_SEEDS[preset])
			expect(activeSeed()).toBe(BRAND_PRESET_SEEDS[preset])
			expect(schemeForSeed(theme.seed)).toBe('fidelity')
		}
		// A custom colour leaves the preset and goes through the tonal scheme.
		setThemeSeed('#2e7d32')
		expect(schemeForSeed(theme.seed)).toBe('tonal')
		// The brand swatch stays faithful.
		setThemeSeed(null)
		expect(schemeForSeed(theme.seed)).toBe('fidelity')
	})

	it('resolves light and dark without a window', () => {
		expect(resolvesDark('dark')).toBe(true)
		expect(resolvesDark('light')).toBe(false)
		expect(resolvesDark('system')).toBe(false)
	})

	it('reports the polarity it painted, for the artwork that follows it', () => {
		setThemeMode('dark')
		expect(painted.dark).toBe(true)
		setThemeMode('light')
		expect(painted.dark).toBe(false)
	})

	it('follows the system scheme in system mode', () => {
		// The mark picks its artwork from this flag, so a scheme the palette
		// follows without touching the stored mode has to reach it too.
		vi.stubGlobal('window', {
			matchMedia: () => ({ matches: true, addEventListener: () => {} }),
		})
		try {
			setThemeMode('system')
			expect(painted.dark).toBe(true)
		} finally {
			vi.unstubAllGlobals()
		}
		setThemeMode('system')
		expect(painted.dark).toBe(false)
	})

	it('switches the style and ignores an unknown stored style', () => {
		expect(
			parseThemeChoice('{"seed":null,"mode":"system","style":"glass"}').style,
		).toBe('neutral')
		setThemeStyle('material')
		expect(theme.style).toBe('material')
		setThemeStyle('neutral')
		expect(theme.style).toBe('neutral')
	})
})
