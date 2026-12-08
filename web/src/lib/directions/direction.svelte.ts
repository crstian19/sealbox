/**
 * The three visual directions, opt-in and development only.
 *
 * Each direction owns its look in its own file (a/a.css, b/b.css, c/c.css)
 * and its extra markup in its own folder. Every direction rule is scoped to
 * html[data-direction="a|b|c"], so without the attribute the page is exactly
 * the current design: the test suite and a production build never see one.
 *
 * The attribute is set from ?direction=a|b|c in development only. To make one
 * direction the default later, drop its scoping and delete the other two.
 */

export type Direction = 'a' | 'b' | 'c'

/** The accepted names, in the order they appear in the docs. */
const NAMES: readonly Direction[] = ['a', 'b', 'c']

/**
 * parseDirection returns the direction asked for in `search`, or '' for the
 * current look. A build without a dev server (dev = false) always answers '',
 * so the query string can never change the shipped UI.
 */
export function parseDirection(search: string, dev: boolean): Direction | '' {
	if (!dev) return ''
	const asked = new URLSearchParams(search)
		.get('direction')
		?.trim()
		.toLowerCase()
	return NAMES.find((name) => name === asked) ?? ''
}

/** current is the direction of this page, '' for the current look. */
export const direction = $state({ current: '' as Direction | '' })

/**
 * startDirection reads the query once and writes the attribute on <html>.
 * The layout calls it before the first paint, so a direction never flashes
 * the current look first.
 */
export function startDirection(): void {
	if (typeof window === 'undefined') return
	direction.current = parseDirection(
		window.location.search,
		import.meta.env.DEV,
	)
	const el = document.documentElement
	if (direction.current) el.dataset.direction = direction.current
	else delete el.dataset.direction
}
