// WCAG 2.2 contrast, computed from the hex tokens the theme emits: the
// palette tests read the same strings the browser will and check the pairs
// the interface actually paints.

import type { Rgb } from './css-color'
import { parseCssColor } from './css-color'

/**
 * MIN_CONTRAST_AA is the WCAG AA ratio for normal-size text. The generated
 * palette must clear it for every text/background pair the UI uses, in light
 * and dark, for any seed.
 */
export const MIN_CONTRAST_AA = 4.5

/** MIN_CONTROL_CONTRAST is the WCAG 2.2 non-text bar for control boundaries
 * and selected controls (1.4.11). */
export const MIN_CONTROL_CONTRAST = 3

/** contrastRatio is (lighter + 0.05) / (darker + 0.05) for two colours. */
export function contrastRatio(a: string, b: string): number {
	const first = luminance(a)
	const second = luminance(b)
	if (first === null || second === null) return 0
	const lighter = Math.max(first, second)
	const darker = Math.min(first, second)
	return (lighter + 0.05) / (darker + 0.05)
}

/** luminance is the WCAG relative luminance of a CSS colour. */
export function luminance(color: string): number | null {
	const rgb = parseCssColor(color)
	return rgb ? relativeLuminance(rgb) : null
}

/** relativeLuminance applies the WCAG sRGB coefficients to one colour. */
export function relativeLuminance({ r, g, b }: Rgb): number {
	const [red, green, blue] = [r, g, b].map((channel) => {
		const c = channel / 255
		return c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4
	})
	return 0.2126 * (red ?? 0) + 0.7152 * (green ?? 0) + 0.0722 * (blue ?? 0)
}
