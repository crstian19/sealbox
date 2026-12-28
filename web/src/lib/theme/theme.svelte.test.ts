import { afterEach, beforeEach, describe, expect, it, vi } from 'vite-plus/test'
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
	THEME_STORAGE_KEY,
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
		// No seed means no colour was chosen yet: follow the instance default.
		expect(parseThemeChoice('{"mode":"dark","style":"material"}')).toEqual({
			mode: 'dark',
			style: 'material',
		})
	})

	it('falls back to no colour choice and the system on junk', () => {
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
				mode: 'system',
				style: 'neutral',
			})
		}
		// An unusable colour is dropped, not turned into the brand swatch.
		expect(parseThemeChoice('{"seed":"not-a-colour","mode":"dark"}')).toEqual({
			mode: 'dark',
			style: 'neutral',
		})
	})

	it('round-trips through storage', () => {
		for (const choice of [
			{ mode: 'dark' as const, style: 'material' as const },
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

/** freshTheme loads a not-yet-started theme module with fake storage. */
async function freshTheme(stored: string | null = null) {
	const store = new Map<string, string>()
	if (stored !== null) store.set(THEME_STORAGE_KEY, stored)
	vi.stubGlobal('window', {})
	vi.stubGlobal('localStorage', {
		getItem: (key: string) => store.get(key) ?? null,
		setItem: (key: string, value: string) => {
			store.set(key, value)
		},
		removeItem: (key: string) => {
			store.delete(key)
		},
	})
	vi.resetModules()
	const mod = await import('./theme.svelte')
	return { mod, store }
}

/** settle lets the async first paint finish. */
async function settle(): Promise<void> {
	await Promise.resolve()
	await Promise.resolve()
}

describe('theme init and instance branding', () => {
	afterEach(() => {
		vi.unstubAllGlobals()
	})

	it('follows the instance preset after a mode-only change and reload', async () => {
		const first = await freshTheme()
		first.mod.initTheme()
		await settle()
		first.mod.applyInstanceBranding({
			preset: 'lacre',
			themePicker: true,
			themeStyle: 'neutral',
		})
		expect(first.mod.theme.seed).toBe(BRAND_PRESET_SEEDS.lacre)

		first.mod.setThemeMode('dark')
		expect(first.mod.theme.seed).toBe(BRAND_PRESET_SEEDS.lacre)
		const raw = first.store.get(THEME_STORAGE_KEY)
		expect(raw).toBeDefined()
		expect(raw).not.toContain(BRAND_PRESET_SEEDS.lacre)
		expect(JSON.parse(raw ?? '{}')).toEqual({
			mode: 'dark',
			style: 'neutral',
		})

		const second = await freshTheme(raw ?? null)
		second.mod.initTheme()
		await settle()
		second.mod.applyInstanceBranding({
			preset: 'ciruela',
			themePicker: true,
			themeStyle: 'neutral',
		})
		expect(second.mod.theme.mode).toBe('dark')
		expect(second.mod.theme.seed).toBe(BRAND_PRESET_SEEDS.ciruela)
	})

	it('follows the instance preset after a style-only change and reload', async () => {
		const first = await freshTheme()
		first.mod.initTheme()
		await settle()
		first.mod.applyInstanceBranding({
			preset: 'lacre',
			themePicker: true,
			themeStyle: 'neutral',
		})
		first.mod.setThemeStyle('material')
		const raw = first.store.get(THEME_STORAGE_KEY)
		expect(JSON.parse(raw ?? '{}')).toEqual({
			mode: 'system',
			style: 'material',
		})

		const second = await freshTheme(raw ?? null)
		second.mod.initTheme()
		await settle()
		second.mod.applyInstanceBranding({
			preset: 'ciruela',
			themePicker: true,
			themeStyle: 'neutral',
		})
		expect(second.mod.theme.style).toBe('material')
		expect(second.mod.theme.seed).toBe(BRAND_PRESET_SEEDS.ciruela)
	})

	it('follows the preset when branding arrives after a mode change', async () => {
		const { mod, store } = await freshTheme()
		mod.initTheme()
		await settle()
		mod.setThemeMode('dark')
		mod.applyInstanceBranding({
			preset: 'lacre',
			themePicker: true,
			themeStyle: 'neutral',
		})
		expect(mod.theme.seed).toBe(BRAND_PRESET_SEEDS.lacre)
		expect(JSON.parse(store.get(THEME_STORAGE_KEY) ?? '{}')).toEqual({
			mode: 'dark',
			style: 'neutral',
		})
	})

	it('keeps old stored colours and the brand swatch readable', async () => {
		const seeded = await freshTheme(
			JSON.stringify({ seed: '#0B57D0', mode: 'dark', style: 'material' }),
		)
		seeded.mod.initTheme()
		await settle()
		expect(seeded.mod.theme.seed).toBe('#0b57d0')
		seeded.mod.applyInstanceBranding({
			preset: 'lacre',
			themePicker: true,
			themeStyle: 'neutral',
		})
		expect(seeded.mod.theme.seed).toBe('#0b57d0')
		expect(seeded.mod.theme.style).toBe('material')

		const brand = await freshTheme(
			JSON.stringify({ seed: null, mode: 'light', style: 'neutral' }),
		)
		brand.mod.initTheme()
		await settle()
		brand.mod.applyInstanceBranding({
			preset: 'lacre',
			themePicker: true,
			themeStyle: 'neutral',
		})
		expect(brand.mod.theme.seed).toBeNull()
	})

	it('locks a stored choice to the operator preset when the picker is off', async () => {
		const { mod } = await freshTheme(
			JSON.stringify({ seed: '#0b57d0', mode: 'dark', style: 'neutral' }),
		)
		mod.initTheme()
		await settle()
		mod.applyInstanceBranding({
			preset: 'lacre',
			themePicker: false,
			themeStyle: 'material',
		})
		expect(mod.theme.seed).toBe(BRAND_PRESET_SEEDS.lacre)
		expect(mod.theme.style).toBe('material')
	})
})
