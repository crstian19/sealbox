// The seeds the picker offers: the instance brand colour first, then a
// even spread of hues so a person can tell the palettes apart.
import type { I18nKey } from '../i18n.svelte'

/** DEFAULT_SEED is the sealbox --brand value (oklch(0.52 0.19 275)), used
 * when the brand stylesheet does not set one. */
export const DEFAULT_SEED = '#4e56d3'

/** PresetSeed is one row of the picker. `seed` null means "the instance
 * brand colour", which is only known once the page is painted. */
export interface PresetSeed {
	readonly id: string
	readonly seed: string | null
	readonly label: I18nKey
}

/** PRESETS is the picker order. The brand seed comes first because it is
 * the instance default; the rest walk the hue circle. */
export const PRESETS: readonly PresetSeed[] = [
	{ id: 'brand', seed: null, label: 'themeBrand' },
	{ id: 'blue', seed: '#0b57d0', label: 'themeBlue' },
	{ id: 'teal', seed: '#00796b', label: 'themeTeal' },
	{ id: 'green', seed: '#2e7d32', label: 'themeGreen' },
	{ id: 'amber', seed: '#b26a00', label: 'themeAmber' },
	{ id: 'orange', seed: '#bf360c', label: 'themeOrange' },
	{ id: 'rose', seed: '#c2185b', label: 'themeRose' },
	{ id: 'violet', seed: '#6750a4', label: 'themeViolet' },
] as const

/** presetSeed normalises a stored seed to the value the palette generator
 * takes, reading `null` as "the brand colour". */
export function presetSeed(seed: string | null, brandSeed: string): string {
	return seed ?? brandSeed
}
