// Material You dynamic colour: one seed colour in, the CSS custom properties
// the interface renders with out. The palette comes from Google's
// material-color-utilities `SchemeTonalSpot`, the Android default, so every
// role is a tone of the seed and each text/background pair keeps Material's
// contrast guarantees (WCAG AA for normal text at contrast level 0).

import type { DynamicScheme } from '@material/material-color-utilities'
import {
	argbFromHex,
	type DynamicColor,
	Hct,
	hexFromArgb,
	MaterialDynamicColors,
	SchemeFidelity,
	SchemeTonalSpot,
	TonalPalette,
} from '@material/material-color-utilities'
import { hexFromRgb, parseCssColor } from './css-color'
import { generateNeutralTheme } from './neutral'
import type { ThemeStyle } from './styles'

/** ThemeTokens maps a CSS custom property name to the value to set on <html>. */
export type ThemeTokens = Record<string, string>

/**
 * CONTENT_PAIRS are the (background, text) token pairs the interface paints:
 * every one clears WCAG AA in light and dark for any seed. The tests read the
 * same list, so a role added here without meeting the bar fails the suite.
 */
export const CONTENT_PAIRS: readonly (readonly [string, string])[] = [
	['--color-base-100', '--color-base-content'],
	['--color-base-200', '--color-base-content'],
	['--color-base-300', '--color-base-content'],
	['--color-primary', '--color-primary-content'],
	['--color-secondary', '--color-secondary-content'],
	['--color-accent', '--color-accent-content'],
	['--color-neutral', '--color-neutral-content'],
	['--color-info', '--color-info-content'],
	['--color-success', '--color-success-content'],
	['--color-warning', '--color-warning-content'],
	['--color-error', '--color-error-content'],
] as const

/** Semantic hues Material has no role for. The tone pair is Material's own
 * (fill 40/80, content 100/20), so the contrast guarantee holds. */
const SUCCESS = { hue: 152, chroma: 38 }
const WARNING = { hue: 75, chroma: 62 }

/**
 * ThemeScheme is which Material scheme builds the palette.
 *
 * TonalSpot is the Android default: every role is a tone of the seed, and the
 * primary is a tone of it rather than the colour itself. Fidelity is for the
 * instance brand: it keeps the brand's own colour (and its hue) as the primary
 * role, so a company colour still looks like that company through the theme.
 */
export type ThemeScheme = 'tonal' | 'fidelity'

/** schemeFor picks the Material scheme for the choice. */
function schemeFor(
	source: Hct,
	dark: boolean,
	scheme: ThemeScheme,
): DynamicScheme {
	return scheme === 'fidelity'
		? new SchemeFidelity(source, dark, 0)
		: new SchemeTonalSpot(source, dark, 0)
}

/**
 * generateTheme turns one seed colour into every token the app paints with:
 * the daisyUI theme variables, the sealbox tokens in app.css and the
 * aurora-ui aliases. Deterministic: the same seed and mode always give the
 * same strings.
 */
export function generateTheme(
	seed: string,
	dark: boolean,
	schemeName: ThemeScheme = 'tonal',
	style: ThemeStyle = 'material',
): ThemeTokens {
	if (style === 'neutral') return generateNeutralTheme(seed, dark)
	const source = Hct.fromInt(argbFromHex(seed))
	const scheme = schemeFor(source, dark, schemeName)
	/** role resolves one Material role through the scheme. */
	const role = (color: DynamicColor): string =>
		hexFromArgb(color.getArgb(scheme))

	const primary = role(MaterialDynamicColors.primary)
	const onPrimary = role(MaterialDynamicColors.onPrimary)
	const secondary = role(MaterialDynamicColors.secondaryContainer)
	const onSecondary = role(MaterialDynamicColors.onSecondaryContainer)
	const tertiary = role(MaterialDynamicColors.tertiary)
	const onTertiary = role(MaterialDynamicColors.onTertiary)
	const neutral = role(MaterialDynamicColors.inverseSurface)
	const onNeutral = role(MaterialDynamicColors.inverseOnSurface)
	const error = role(MaterialDynamicColors.error)
	const onError = role(MaterialDynamicColors.onError)
	const onSurface = role(MaterialDynamicColors.onSurface)
	const onSurfaceVariant = role(MaterialDynamicColors.onSurfaceVariant)
	const surface = role(MaterialDynamicColors.surface)
	const surfaceLowest = role(MaterialDynamicColors.surfaceContainerLowest)
	const surfaceLow = role(MaterialDynamicColors.surfaceContainerLow)
	const surfaceContainer = role(MaterialDynamicColors.surfaceContainer)
	const outline = role(MaterialDynamicColors.outline)
	const outlineVariant = role(MaterialDynamicColors.outlineVariant)

	const success = semanticPalette(SUCCESS.hue, SUCCESS.chroma, dark)
	const warning = semanticPalette(WARNING.hue, WARNING.chroma, dark)

	// The page sits one step below the cards in light and one step above them
	// in dark, the way Material stacks surfaces; --surface-sunken is always the
	// furthest from the page so a nested fill stays visible in both modes.
	const page = dark ? surfaceLowest : surface
	const card = dark ? surfaceLow : surfaceLowest
	const sunken = dark ? surface : surfaceContainer

	const hue = source.hue.toFixed(1)

	return {
		// The seed itself, so the picker can show it and CSS can read it back.
		'--theme-seed': seed.toLowerCase(),

		// daisyUI theme variables.
		'--color-base-100': card,
		'--color-base-200': dark ? surface : surfaceLow,
		'--color-base-300': outlineVariant,
		'--color-base-content': onSurface,
		'--color-primary': primary,
		'--color-primary-content': onPrimary,
		'--color-secondary': secondary,
		'--color-secondary-content': onSecondary,
		'--color-accent': tertiary,
		'--color-accent-content': onTertiary,
		'--color-neutral': neutral,
		'--color-neutral-content': onNeutral,
		'--color-info': primary,
		'--color-info-content': onPrimary,
		'--color-success': success.fill,
		'--color-success-content': success.content,
		'--color-warning': warning.fill,
		'--color-warning-content': warning.content,
		'--color-error': error,
		'--color-error-content': onError,

		// sealbox tokens (web/src/app.css).
		'--brand': primary,
		'--brand-hover': `color-mix(in oklch, ${primary} 88%, ${dark ? 'white' : 'black'})`,
		'--brand-contrast': onPrimary,
		'--brand-soft': `color-mix(in oklch, ${primary} 12%, transparent)`,
		'--bg': page,
		'--surface': card,
		'--surface-sunken': sunken,
		'--line': outlineVariant,
		'--line-strong': outline,
		'--control-border': outline,
		'--text': onSurface,
		'--text-muted': onSurfaceVariant,
		// A solid blend so the faint text stays at 6:1 or better on every
		// surface in light and dark, and the contrast test can read it.
		'--text-faint': mixHex(onSurfaceVariant, card, 0.92),
		'--selection-ring': onSurface,
		'--danger': error,
		'--danger-soft': `color-mix(in oklch, ${error} 12%, transparent)`,
		'--success': success.fill,
		'--shadow-card': dark
			? `0 1px 2px oklch(0 0 0 / 0.4), 0 12px 32px -12px oklch(0 0 0 / 0.6)`
			: `0 1px 2px oklch(0.2 0.02 ${hue} / 0.06), 0 8px 24px -8px oklch(0.2 0.02 ${hue} / 0.12)`,

		// aurora-ui aliases, the same roles app.css maps from the tokens above.
		'--aurora-accent': primary,
		'--aurora-on-accent': onPrimary,
		'--aurora-glow': primary,
		'--aurora-ink': onSurface,
		'--aurora-ink-soft': onSurfaceVariant,
		'--aurora-surface': sunken,
		'--aurora-fill': card,
		'--aurora-fill-hover': sunken,
		'--aurora-edge': outline,
		'--aurora-danger': error,
		'--aurora-success': success.fill,
		'--aurora-on-success': success.content,
		'--aurora-switch-off': outline,
		'--aurora-toast-bg': card,
	}
}

/** mixHex blends two hex colours in sRGB, weight being the first colour's share. */
function mixHex(from: string, to: string, weight: number): string {
	const a = parseCssColor(from)
	const b = parseCssColor(to)
	if (!a || !b) return from
	return hexFromRgb({
		r: a.r * weight + b.r * (1 - weight),
		g: a.g * weight + b.g * (1 - weight),
		b: a.b * weight + b.b * (1 - weight),
	})
}

/** semanticPalette builds one fixed-hue role with Material's tone pair. */
function semanticPalette(
	hue: number,
	chroma: number,
	dark: boolean,
): { fill: string; content: string } {
	const palette = TonalPalette.fromHueAndChroma(hue, chroma)
	return dark
		? {
				fill: hexFromArgb(palette.tone(80)),
				content: hexFromArgb(palette.tone(20)),
			}
		: {
				fill: hexFromArgb(palette.tone(40)),
				content: hexFromArgb(palette.tone(100)),
			}
}
