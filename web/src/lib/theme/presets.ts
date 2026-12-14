// The seeds the picker offers: the three sealbox brand presets first, then the
// instance brand colour and an even spread of hues so a person can tell the
// palettes apart.
import type { Key } from '../i18n/en'

/** DEFAULT_SEED is the sealbox --brand value (oklch(0.52 0.19 275)), used
 * when a brand stylesheet does not set one and the brand swatch is chosen. */
export const DEFAULT_SEED = '#4e56d3'

/** BrandPreset is one of the approved sealbox colour kits. */
export type BrandPreset = 'terminal' | 'lacre' | 'ciruela'

/** DEFAULT_BRAND_PRESET is the instance preset with no configuration. */
export const DEFAULT_BRAND_PRESET: BrandPreset = 'terminal'

/** BRAND_PRESETS is the approved order of the brand presets. */
export const BRAND_PRESETS: readonly BrandPreset[] = [
	'terminal',
	'lacre',
	'ciruela',
] as const

/** BRAND_PRESET_SEEDS maps each brand preset to its accent colour, which is
 * the Material seed the faithful scheme turns into the primary role. */
export const BRAND_PRESET_SEEDS: Record<BrandPreset, string> = {
	terminal: '#b4f23a',
	lacre: '#e0412f',
	ciruela: '#ff7a9a',
}

/** BRAND_PRESET_LABELS maps each preset to its picker label. */
export const BRAND_PRESET_LABELS: Record<BrandPreset, Key> = {
	terminal: 'themeTerminal',
	lacre: 'themeLacre',
	ciruela: 'themeCiruela',
}

/** isBrandPreset narrows a value to one of the three approved presets. */
export function isBrandPreset(value: unknown): value is BrandPreset {
	return (
		typeof value === 'string' &&
		(BRAND_PRESETS as readonly string[]).includes(value)
	)
}

/** parseBrandPreset reads an env or branding value, falling back to the
 * default terminal preset when it is missing or unknown. */
export function parseBrandPreset(value: unknown): BrandPreset {
	return isBrandPreset(value) ? value : DEFAULT_BRAND_PRESET
}

/** brandPresetSeed returns the seed colour of one preset. */
export function brandPresetSeed(preset: BrandPreset): string {
	return BRAND_PRESET_SEEDS[preset]
}

/** defaultSeedFor is the default seed of an instance: a mounted brand
 * stylesheet wins (null means the brand swatch), else the configured preset. */
export function defaultSeedFor(
	preset: BrandPreset,
	hasBrandCSS: boolean,
): string | null {
	if (hasBrandCSS) return null
	return BRAND_PRESET_SEEDS[preset]
}

/** brandPresetForSeed returns the preset one seed belongs to, or null when
 * the seed is a custom colour or a generic swatch. */
export function brandPresetForSeed(seed: string | null): BrandPreset | null {
	if (seed === null) return null
	const lower = seed.toLowerCase()
	for (const preset of BRAND_PRESETS) {
		if (BRAND_PRESET_SEEDS[preset] === lower) return preset
	}
	return null
}

/** PresetSeed is one row of the picker. `seed` null means "the instance
 * brand colour", which is only known once the page is painted. */
export interface PresetSeed {
	readonly id: string
	readonly seed: string | null
	readonly label: Key
}

/** PRESETS is the picker order. The three brand presets open the row, then
 * the instance brand colour and the hues that walk the circle. */
export const PRESETS: readonly PresetSeed[] = [
	...BRAND_PRESETS.map((preset) => ({
		id: preset,
		seed: BRAND_PRESET_SEEDS[preset],
		label: BRAND_PRESET_LABELS[preset],
	})),
	{ id: 'brand', seed: null, label: 'themeBrand' },
	{ id: 'blue', seed: '#0b57d0', label: 'themeBlue' },
	{ id: 'teal', seed: '#00796b', label: 'themeTeal' },
	{ id: 'green', seed: '#2e7d32', label: 'themeGreen' },
	{ id: 'amber', seed: '#b26a00', label: 'themeAmber' },
	{ id: 'orange', seed: '#bf360c', label: 'themeOrange' },
	{ id: 'rose', seed: '#c2185b', label: 'themeRose' },
	{ id: 'violet', seed: '#6750a4', label: 'themeViolet' },
] as const
