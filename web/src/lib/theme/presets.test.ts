import { describe, expect, it } from 'vite-plus/test'
import {
	BRAND_PRESET_SEEDS,
	BRAND_PRESETS,
	brandPresetForSeed,
	brandPresetSeed,
	DEFAULT_BRAND_PRESET,
	defaultSeedFor,
	isBrandPreset,
	PRESETS,
	parseBrandPreset,
} from './presets'
import { schemeForSeed } from './theme.svelte'

describe('brand presets', () => {
	it('ships the three approved kits in order with their accent seeds', () => {
		expect(BRAND_PRESETS).toEqual(['terminal', 'lacre', 'ciruela'])
		expect(BRAND_PRESET_SEEDS).toEqual({
			terminal: '#b4f23a',
			lacre: '#e0412f',
			ciruela: '#ff7a9a',
		})
		expect(DEFAULT_BRAND_PRESET).toBe('terminal')
		for (const preset of BRAND_PRESETS) {
			expect(brandPresetSeed(preset)).toBe(BRAND_PRESET_SEEDS[preset])
		}
	})

	it('opens the picker row with the three presets before the other swatches', () => {
		expect(PRESETS.slice(0, 3).map((preset) => preset.id)).toEqual([
			'terminal',
			'lacre',
			'ciruela',
		])
		expect(PRESETS.slice(0, 3).map((preset) => preset.seed)).toEqual([
			'#b4f23a',
			'#e0412f',
			'#ff7a9a',
		])
		expect(PRESETS.find((preset) => preset.id === 'brand')?.seed).toBeNull()
	})

	it('drops the generic swatches that repeat the brand presets', () => {
		expect(PRESETS.map((preset) => preset.id)).toEqual([
			'terminal',
			'lacre',
			'ciruela',
			'brand',
			'blue',
			'teal',
			'amber',
			'violet',
		])
		const seeds = PRESETS.flatMap((preset) =>
			preset.seed ? [preset.seed] : [],
		)
		expect(new Set(seeds).size).toBe(seeds.length)
	})

	it('validates and defaults env/branding values strictly', () => {
		for (const preset of BRAND_PRESETS) {
			expect(isBrandPreset(preset)).toBe(true)
			expect(parseBrandPreset(preset)).toBe(preset)
		}
		for (const value of [undefined, null, '', 'menta', 'Terminal', 42]) {
			expect(isBrandPreset(value), String(value)).toBe(false)
			expect(parseBrandPreset(value)).toBe('terminal')
		}
	})

	it('maps a seed back to its preset, ignoring case', () => {
		expect(brandPresetForSeed('#B4F23A')).toBe('terminal')
		expect(brandPresetForSeed('#e0412f')).toBe('lacre')
		expect(brandPresetForSeed('#ff7a9a')).toBe('ciruela')
		expect(brandPresetForSeed('#0b57d0')).toBeNull()
		expect(brandPresetForSeed(null)).toBeNull()
	})

	it('defaults to terminal unless a brand stylesheet overrides it', () => {
		expect(defaultSeedFor('terminal', false)).toBe('#b4f23a')
		expect(defaultSeedFor('lacre', false)).toBe('#e0412f')
		expect(defaultSeedFor('ciruela', false)).toBe('#ff7a9a')
		expect(defaultSeedFor('lacre', true)).toBeNull()
	})

	it('uses the faithful scheme for presets and the tonal one for picks', () => {
		expect(schemeForSeed('#b4f23a')).toBe('fidelity')
		expect(schemeForSeed('#e0412f')).toBe('fidelity')
		expect(schemeForSeed('#ff7a9a')).toBe('fidelity')
		expect(schemeForSeed(null)).toBe('fidelity')
		expect(schemeForSeed('#0b57d0')).toBe('tonal')
		expect(schemeForSeed('#123456')).toBe('tonal')
	})
})
