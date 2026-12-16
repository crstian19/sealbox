// Clipboard helpers shared by the copy fallbacks. The leave guard stands down
// only after a copy that worked, so the keys report the outcome they saw.

import { i18n, t } from './i18n.svelte'

/** copyFailedLabel tells the reader how to copy the text the fallback has
 * selected: the keys of this computer, or just the text on a touch screen,
 * which has none. */
export function copyFailedLabel(): string {
	if (globalThis.matchMedia?.('(pointer: coarse)').matches)
		return t('copyFailedTouch')
	const mac = /Mac/.test(globalThis.navigator?.platform ?? '')
	const key = mac ? 'Cmd' : i18n.lang === 'de' ? 'Strg' : 'Ctrl'
	return t('copyFailed', { key })
}

/**
 * selectionHolds reports whether the selection takes all of text. Part of it
 * is not enough: the rest would still be lost. Whitespace does not count,
 * because a selection across blocks brings line breaks of its own.
 */
export function selectionHolds(text: string): boolean {
	const bare = (s: string) => s.replace(/\s+/g, '')
	return bare(window.getSelection()?.toString() ?? '').includes(bare(text))
}
