// The plain-text fields of the create and the respond page share these: the
// byte count the §9 limit is measured in and the Ctrl/⌘ Enter shortcut. No
// DOM beyond the event they receive.

/** textBytes counts the UTF-8 bytes of s, the unit of the §9 text limit. */
export function textBytes(s: string): number {
	return new TextEncoder().encode(s).length
}

/** SHORTCUT_KEYS is this platform's submit shortcut, for the hint under the
 * key. The hint is hidden where there is no keyboard to press it on. */
export const SHORTCUT_KEYS =
	typeof navigator !== 'undefined' && /Mac|iPhone|iPad/.test(navigator.platform)
		? '⌘ Enter'
		: 'Ctrl Enter'

/**
 * submitOnShortcut submits the surrounding form on Ctrl/⌘ Enter. The aurora
 * key stays the only submit control; this only forwards the keystroke.
 */
export function submitOnShortcut(e: KeyboardEvent): void {
	if (e.key === 'Enter' && (e.metaKey || e.ctrlKey)) {
		e.preventDefault()
		;(e.currentTarget as HTMLElement).closest('form')?.requestSubmit()
	}
}
