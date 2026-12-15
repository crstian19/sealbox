// The three SEALBOX_INTRO modes: how much the create page explains below the
// form. Short is the default; off hides the explainer entirely.

/** IntroMode is one of the explainer modes an instance can configure. */
export type IntroMode = 'full' | 'short' | 'off'

/** DEFAULT_INTRO is the explainer mode with no configuration. */
export const DEFAULT_INTRO: IntroMode = 'short'

/** INTRO_MODES is every accepted value of SEALBOX_INTRO. */
export const INTRO_MODES: readonly IntroMode[] = [
	'full',
	'short',
	'off',
] as const

/** isIntroMode narrows a value to one of the explainer modes. */
export function isIntroMode(value: unknown): value is IntroMode {
	return (
		typeof value === 'string' &&
		(INTRO_MODES as readonly string[]).includes(value)
	)
}

/** parseIntro reads an env or branding value, falling back to short when it is
 * missing or unknown. */
export function parseIntro(value: unknown): IntroMode {
	return isIntroMode(value) ? value : DEFAULT_INTRO
}
