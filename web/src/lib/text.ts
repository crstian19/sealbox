// The plain-text fields of the create and the respond page share these: the
// byte count the §9 limit is measured in and the Ctrl/⌘ Enter shortcut. No
// DOM beyond the event they receive.

import { i18n } from './i18n.svelte'

/** textBytes counts the UTF-8 bytes of s, the unit of the §9 text limit. */
export function textBytes(s: string): number {
	return new TextEncoder().encode(s).length
}

/**
 * approxChars turns n bytes into characters of the kind s is written in. The
 * limit is in bytes, but a reader counts letters: in plain ASCII they are the
 * same, and an accent, a symbol or an emoji takes two to four bytes.
 */
export function approxChars(s: string, n: number): number {
	const bytes = textBytes(s)
	if (bytes === 0) return n
	let chars = 0
	for (const _ of s) chars++
	return Math.round((n * chars) / bytes)
}

/** shortcutKeys is this platform's submit shortcut, for the hint under the
 * key: Cmd on a Mac, Strg on a German keyboard and Ctrl elsewhere. The hint
 * is hidden where there is no keyboard to press it on. */
export function shortcutKeys(): string {
	const mac =
		typeof navigator !== 'undefined' &&
		/Mac|iPhone|iPad/.test(navigator.platform ?? '')
	if (mac) return '⌘ Enter'
	return i18n.lang === 'de' ? 'Strg Enter' : 'Ctrl Enter'
}

/**
 * submitOnShortcut submits the surrounding form on Ctrl/⌘ Enter by pressing
 * the form's own aurora key, so the key enters its saving phase and says what
 * is happening while the request runs (WCAG 4.1.3). A missing or disabled key
 * means the form cannot submit, so the shortcut does nothing.
 */
export function submitOnShortcut(e: KeyboardEvent): void {
	if (e.key !== 'Enter' || !(e.metaKey || e.ctrlKey)) return
	e.preventDefault()
	const form = (e.currentTarget as HTMLElement).closest('form')
	const key = form?.querySelector<HTMLButtonElement>(
		'[data-testid$="-submit"] button.key:not(.retry)',
	)
	key?.click()
}
