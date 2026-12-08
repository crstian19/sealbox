/**
 * keyDisabled applies the disabled state to an aurora key.
 *
 * The aurora keys own their <button>: ActionButton only disables itself while
 * it runs and ProgressButton has no disabled state at all, and neither takes a
 * `disabled` prop. A form that cannot be sent yet still has to say so, so this
 * action sets the attribute on the key the component renders. The disabled
 * look is `.key-row .key:disabled` in app.css.
 *
 * Two things need the observer: the component mounts its button after this
 * action runs on the wrapper, and its own attribute pass can write the key
 * back to enabled right after. Only the disabled direction is enforced; while
 * the key is enabled the component stays in charge of disabling itself during
 * a run.
 */
export function keyDisabled(node: HTMLElement, disabled: boolean) {
	let current = disabled

	/** The keys of the row: ProgressButton's × pill cancels a run and stays
	 * pressable, so it is never disabled here. */
	const keys = () =>
		[...node.querySelectorAll<HTMLButtonElement>('button')].filter(
			(key) => !key.classList.contains('x'),
		)

	const disable = () => {
		if (!current) return
		for (const key of keys()) {
			if (!key.disabled) key.disabled = true
		}
	}

	const observer = new MutationObserver(disable)
	observer.observe(node, {
		childList: true,
		subtree: true,
		attributes: true,
		attributeFilter: ['disabled'],
	})
	disable()

	return {
		update(next: boolean) {
			current = next
			if (next) disable()
			else {
				for (const key of keys()) key.disabled = false
			}
		},
		destroy() {
			observer.disconnect()
		},
	}
}
