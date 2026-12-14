// Focus management for state transitions (WCAG 2.4.3, 4.1.3): when one screen
// replaces another, focus lands on the new heading (tabindex="-1") instead of
// falling to the <body>, so keyboard and screen-reader users hear what changed
// without a live region stealing the announcement order.

import { tick } from 'svelte'

/** focusAfterRender moves focus to the element get() returns once the DOM has
 * rendered it: the caller passes a getter because the element only exists
 * after the state change that shows it. */
export async function focusAfterRender(
	get: () => HTMLElement | null | undefined,
): Promise<void> {
	await tick()
	get()?.focus()
}
