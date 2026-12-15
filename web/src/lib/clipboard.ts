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

/** selectionTouches reports whether a manual copy takes text from el. */
export function selectionTouches(el: Node | undefined): boolean {
	const selection = window.getSelection()
	return (
		el !== undefined &&
		selection !== null &&
		!selection.isCollapsed &&
		selection.containsNode(el, true)
	)
}
