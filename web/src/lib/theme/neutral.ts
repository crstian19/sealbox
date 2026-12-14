// The Neutral style: surfaces, text and lines are plain neutrals; the seed
// colour is only the accent (primary action, selected states, links, focus
// ring and the flipper). The accent is nudged towards black or white in
// sRGB only as far as it needs to clear 3:1 against the surfaces it sits on,
// and the text on top of it is chosen by contrast.

import { contrastRatio, MIN_CONTROL_CONTRAST } from './contrast'
import { hexFromRgb, parseCssColor, parseCssHex } from './css-color'
import type { ThemeTokens } from './scheme'

/** NEUTRAL_ACCENT_MIN is the bar the accent clears against every surface:
 * the segmented pill and the swatches are non-text controls (WCAG 1.4.11). */
export const NEUTRAL_ACCENT_MIN = MIN_CONTROL_CONTRAST

/** NeutralSurfaces are the seed-independent colours of one polarity. */
interface NeutralPalette {
	surface: string
	bg: string
	sunken: string
	line: string
	lineStrong: string
	controlBorder: string
	text: string
	textMuted: string
	textFaint: string
	danger: string
	dangerContent: string
	success: string
	successContent: string
	warning: string
	warningContent: string
	neutral: string
	neutralContent: string
	shadow: string
}

/** NEUTRAL_LIGHT paints white cards on a near-white page with near-black ink. */
const NEUTRAL_LIGHT: NeutralPalette = {
	surface: '#ffffff',
	bg: '#f7f7f7',
	sunken: '#f0f0f0',
	line: '#e3e3e3',
	lineStrong: '#757575',
	controlBorder: '#757575',
	text: '#111111',
	textMuted: '#4a4a4a',
	textFaint: '#575757',
	danger: '#b3261e',
	dangerContent: '#ffffff',
	success: '#2e7d32',
	successContent: '#ffffff',
	warning: '#8a5300',
	warningContent: '#ffffff',
	neutral: '#111111',
	neutralContent: '#ffffff',
	shadow: '0 1px 2px oklch(0 0 0 / 0.06), 0 8px 24px -8px oklch(0 0 0 / 0.12)',
}

/** NEUTRAL_DARK paints near-black cards and page with near-white ink. */
const NEUTRAL_DARK: NeutralPalette = {
	surface: '#111111',
	bg: '#0a0a0a',
	sunken: '#1a1a1a',
	line: '#2a2a2a',
	lineStrong: '#8a8a8a',
	controlBorder: '#8a8a8a',
	text: '#f5f5f5',
	textMuted: '#b3b3b3',
	textFaint: '#9e9e9e',
	danger: '#f2b8b5',
	dangerContent: '#5c1010',
	success: '#7fd18b',
	successContent: '#0b3d1a',
	warning: '#f0b429',
	warningContent: '#221a00',
	neutral: '#f5f5f5',
	neutralContent: '#111111',
	shadow: '0 1px 2px oklch(0 0 0 / 0.4), 0 12px 32px -12px oklch(0 0 0 / 0.6)',
}

/** mixChannel blends one sRGB channel, amount being the target's share. */
function mixColor(from: string, to: string, amount: number): string {
	const first = parseCssColor(from)
	const second = parseCssColor(to)
	if (!first || !second || amount <= 0) return from
	if (amount >= 1) return to
	return hexFromRgb({
		r: first.r + (second.r - first.r) * amount,
		g: first.g + (second.g - first.g) * amount,
		b: first.b + (second.b - first.b) * amount,
	})
}

/** neutralAccent returns the accent the seed paints in the Neutral style.
 * A seed that already clears the control contrast bar against the lightest
 * surface of the polarity is kept untouched; otherwise the minimum mix
 * towards black (light) or white (dark) that clears it wins. */
export function neutralAccent(seed: string, dark: boolean): string {
	const base = parseCssHex(seed)
	if (!base) return dark ? '#ffffff' : '#000000'
	const palette = dark ? NEUTRAL_DARK : NEUTRAL_LIGHT
	const surfaces = [palette.surface, palette.bg, palette.sunken]
	const clears = (color: string): boolean =>
		surfaces.every(
			(surface) => contrastRatio(color, surface) >= NEUTRAL_ACCENT_MIN,
		)
	if (clears(base)) return base

	const target = dark ? '#ffffff' : '#000000'
	let low = 0
	let high = 1
	for (let step = 0; step < 24; step++) {
		const middle = (low + high) / 2
		if (clears(mixColor(base, target, middle))) high = middle
		else low = middle
	}
	return mixColor(base, target, high)
}

/** onAccent picks the text colour for one accent by contrast: near-black
 * when it clears AA, else white when it does, else pure black (which always
 * clears AA when neither near-black nor white does). */
export function onAccent(accent: string): string {
	if (contrastRatio('#111111', accent) >= 4.5) return '#111111'
	if (contrastRatio('#ffffff', accent) >= 4.5) return '#ffffff'
	return '#000000'
}

/**
 * generateNeutralTheme builds the Neutral palette for one seed and mode.
 * The surfaces, lines, text and semantic roles are the same for every seed;
 * only the accent roles follow it.
 */
export function generateNeutralTheme(seed: string, dark: boolean): ThemeTokens {
	const palette = dark ? NEUTRAL_DARK : NEUTRAL_LIGHT
	const accent = neutralAccent(seed, dark)
	const accentText = onAccent(accent)

	return {
		'--theme-seed': seed.toLowerCase(),

		// daisyUI theme variables.
		'--color-base-100': palette.surface,
		'--color-base-200': palette.sunken,
		'--color-base-300': palette.line,
		'--color-base-content': palette.text,
		'--color-primary': accent,
		'--color-primary-content': accentText,
		'--color-secondary': palette.sunken,
		'--color-secondary-content': palette.text,
		'--color-accent': accent,
		'--color-accent-content': accentText,
		'--color-neutral': palette.neutral,
		'--color-neutral-content': palette.neutralContent,
		'--color-info': accent,
		'--color-info-content': accentText,
		'--color-success': palette.success,
		'--color-success-content': palette.successContent,
		'--color-warning': palette.warning,
		'--color-warning-content': palette.warningContent,
		'--color-error': palette.danger,
		'--color-error-content': palette.dangerContent,

		// sealbox tokens (web/src/app.css).
		'--brand': accent,
		'--brand-hover': mixColor(accent, dark ? '#ffffff' : '#000000', 0.12),
		'--brand-contrast': accentText,
		'--brand-soft': `color-mix(in oklch, ${accent} 12%, transparent)`,
		'--bg': palette.bg,
		'--surface': palette.surface,
		'--surface-sunken': palette.sunken,
		'--line': palette.line,
		'--line-strong': palette.lineStrong,
		'--control-border': palette.controlBorder,
		'--text': palette.text,
		'--text-muted': palette.textMuted,
		'--text-faint': palette.textFaint,
		'--danger': palette.danger,
		'--danger-soft': `color-mix(in oklch, ${palette.danger} 12%, transparent)`,
		'--success': palette.success,
		'--shadow-card': palette.shadow,
		'--selection-ring': accent,

		// aurora-ui aliases, the same roles app.css maps from the tokens above.
		'--aurora-accent': accent,
		'--aurora-on-accent': accentText,
		'--aurora-glow': accent,
		'--aurora-ink': palette.text,
		'--aurora-ink-soft': palette.textMuted,
		'--aurora-surface': palette.sunken,
		'--aurora-fill': palette.surface,
		'--aurora-fill-hover': palette.sunken,
		'--aurora-edge': palette.controlBorder,
		'--aurora-danger': palette.danger,
		'--aurora-success': palette.success,
		'--aurora-on-success': palette.successContent,
		'--aurora-switch-off': palette.controlBorder,
		'--aurora-toast-bg': palette.surface,
	}
}
