// The sealbox mark from the approved kit: a seal (the animal) with its front
// flipper in the accent, set off from the body by a gap. Two variants, and two
// polarities each; the file names are the ones the kit ships, copied verbatim
// into static/logo/ so the artwork is never redrawn here.
//
// The polarity follows the theme the app painted (theme.svelte.ts), not the
// operating system: the picker can fix the palette either way, and the mark
// has to stay readable on the surface it sits on.

/** Variant is the shape of the mark: the seal alone, the horizontal lockup
 * (seal plus the outlined wordmark), or the app tile (an ink plate with the
 * paper seal) for the sizes where the illustration alone is not legible. */
export type Variant = 'symbol' | 'lockup' | 'tile'

/** FILES is the asset of every variant in each polarity. */
export const FILES: Record<Variant, { light: string; dark: string }> = {
	symbol: {
		light: '/logo/symbol-color.svg',
		dark: '/logo/symbol-on-dark.svg',
	},
	lockup: {
		light: '/logo/lockup-horizontal-color.svg',
		dark: '/logo/lockup-horizontal-on-dark.svg',
	},
	// The tile is the app icon: an ink plate with the paper seal, which reads
	// the same on both surfaces, so both polarities name the same file.
	tile: {
		light: '/logo/symbol-tile.svg',
		dark: '/logo/symbol-tile.svg',
	},
}

/** RATIO is width over height of each asset, so an <img> reserves its box
 * before the file arrives and the header never shifts. */
export const RATIO: Record<Variant, number> = {
	// The symbol and the tile viewBoxes are square.
	symbol: 1,
	tile: 1,
	// The lockup viewBox: 918.5 x 264.
	lockup: 918.5 / 264,
}

/** logoFile picks the asset for a variant and the painted polarity. */
export function logoFile(variant: Variant, dark: boolean): string {
	return FILES[variant][dark ? 'dark' : 'light']
}

/** logoWidth is the width that goes with a height, rounded to whole pixels so
 * the mark stays crisp. */
export function logoWidth(variant: Variant, height: number): number {
	return Math.round(height * RATIO[variant])
}
