import { onMount } from 'svelte'

/**
 * mediaQuery tracks a CSS media query in Svelte state.
 *
 * The pages use it to mount exactly one of two controls for the same choice:
 * a phone gets the compact control, a wide screen the roomy one, and the
 * accessible name is never duplicated in the DOM.
 */
export function mediaQuery(query: string) {
	let current = $state(false)
	onMount(() => {
		const list = window.matchMedia(query)
		const sync = () => (current = list.matches)
		sync()
		list.addEventListener('change', sync)
		return () => list.removeEventListener('change', sync)
	})
	return {
		get current() {
			return current
		},
	}
}
