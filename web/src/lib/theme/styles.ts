// The two theme styles the picker offers: Neutral keeps the
// surfaces plain and uses the seed only as the accent; Material tints the
// whole interface from the seed. Neutral is the default.

/** ThemeStyle is one of the two styles the picker offers. */
export type ThemeStyle = 'neutral' | 'material'

/** DEFAULT_THEME_STYLE is the instance style with no configuration. */
export const DEFAULT_THEME_STYLE: ThemeStyle = 'neutral'

/** THEME_STYLES is the picker order of the style switch. */
export const THEME_STYLES: readonly ThemeStyle[] = [
	'neutral',
	'material',
] as const

/** isThemeStyle narrows a value to one of the two styles. */
export function isThemeStyle(value: unknown): value is ThemeStyle {
	return (
		typeof value === 'string' &&
		(THEME_STYLES as readonly string[]).includes(value)
	)
}

/** parseThemeStyle reads an env or branding value, falling back to the
 * default neutral style when it is missing or unknown. */
export function parseThemeStyle(value: unknown): ThemeStyle {
	return isThemeStyle(value) ? value : DEFAULT_THEME_STYLE
}
