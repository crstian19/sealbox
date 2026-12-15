// One guard for every page that holds something that exists nowhere else: a
// draft, a secret whose last view is spent, a link that is shown only once.
// It asks before the page goes away, and only while something would be lost.

import { beforeNavigate } from '$app/navigation'
import { t } from './i18n.svelte'

/** confirmLeave asks whether to give up what the page holds. */
export function confirmLeave(): boolean {
	return window.confirm(t('leaveConfirm'))
}

/**
 * guardLeaving asks before a navigation while atRisk() holds. Call it while
 * the component initialises. Closing or reloading the tab goes through the
 * same hook: SvelteKit runs it from beforeunload with the type 'leave', where
 * cancel() makes the browser ask with its own words.
 */
export function guardLeaving(atRisk: () => boolean): void {
	beforeNavigate((nav) => {
		if (!atRisk()) return
		if (nav.type === 'leave') {
			nav.cancel()
			return
		}
		// A link to this same page keeps the component and all it holds.
		const samePage = nav.to?.url.pathname === nav.from?.url.pathname
		if (samePage && !nav.willUnload) return
		if (!confirmLeave()) nav.cancel()
	})
}
