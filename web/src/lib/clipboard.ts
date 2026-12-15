// Whether something really reached the clipboard. The leave guard stands down
// only after a copy that worked, so it must not trust a key that says so.

/**
 * writeConfirmed writes value and reports whether the browser took it.
 * aurora's CopyButton calls oncopy after a refused write as well, so the
 * caller repeats the write here to learn the outcome.
 */
export async function writeConfirmed(value: string): Promise<boolean> {
	try {
		await navigator.clipboard.writeText(value)
		return true
	} catch {
		return false
	}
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
