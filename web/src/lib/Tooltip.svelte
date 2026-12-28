<script lang="ts">
	// The words behind an icon-only control, for people who see the icon and
	// wonder. It repeats the control's accessible name, so it is hidden from
	// assistive technology instead of being announced twice. It opens on hover and
	// on keyboard focus, stays while the pointer is on it and closes with Escape
	// (WCAG 1.4.13). Touch never opens it: there is no hover to end it with.
	import type { Snippet } from 'svelte'

	let {
		text,
		disabled = false,
		children,
	}: {
		/** The same words as the accessible name of the control inside. */
		text: string
		/** Keeps it closed, for example while the control's own panel is open. */
		disabled?: boolean
		children: Snippet
	} = $props()

	let hovered = $state(false)
	let focused = $state(false)
	let dismissed = $state(false)
	let shown = $derived((hovered || focused) && !dismissed && !disabled)

	/** EDGE is the room the bubble keeps to each side of the page. */
	const EDGE = 8
	let host = $state<HTMLSpanElement>()
	/** anchor is where the control sat when the tooltip opened. */
	let anchor = $state({ left: 0, width: 0, page: 0 })
	let width = $state(0)
	// Centred under the control, then moved in when that would leave the page: a
	// phone has no room to spare on either side of the header.
	let offset = $derived.by(() => {
		const centred = anchor.left + (anchor.width - width) / 2
		const last = anchor.page - width - EDGE
		return Math.max(EDGE, Math.min(centred, last)) - anchor.left
	})
	let arrow = $derived(anchor.width / 2 - offset)

	/** locate reads the control's place before the bubble opens under it. */
	function locate(): void {
		const box = host?.getBoundingClientRect()
		if (!box) return
		const page = document.documentElement.clientWidth
		if (box.left === anchor.left && page === anchor.page) return
		anchor = { left: box.left, width: box.width, page }
	}

	/** follow keeps the bubble under a control that is still moving: the keys
	 * beside it spring to a new width when the language changes. */
	let following = false
	function follow(): void {
		if (following) return
		following = true
		const step = (): void => {
			if (!shown) {
				following = false
				return
			}
			locate()
			requestAnimationFrame(step)
		}
		step()
	}

	function onEnter(event: PointerEvent): void {
		if (event.pointerType === 'touch') return
		locate()
		dismissed = false
		hovered = true
		follow()
	}

	function onFocusIn(event: FocusEvent): void {
		const target = event.target
		if (!(target instanceof Element) || !target.matches(':focus-visible'))
			return
		locate()
		dismissed = false
		focused = true
		follow()
	}
</script>

<svelte:window
	onkeydown={(event) => {
		if (event.key === 'Escape' && shown) dismissed = true
	}}
/>

<span
	class="host"
	bind:this={host}
	role="presentation"
	onpointerenter={onEnter}
	onpointerleave={() => (hovered = false)}
	onfocusin={onFocusIn}
	onfocusout={() => (focused = false)}
>
	{@render children()}
	<span
		class="tip"
		class:shown
		aria-hidden="true"
		data-testid="tooltip"
		bind:offsetWidth={width}
		style:left="{offset}px"
		style:--arrow="{arrow}px"
	>
		<span class="bubble">{text}</span>
	</span>
</span>

<style>
	.host {
		position: relative;
		display: inline-flex;
		flex: none;
	}
	/* Under the control: the header leaves no room above it. The padding joins
	 * the bubble to the control, so the pointer can cross without closing it.
	 * Closed it takes no room at all, or it would widen the page of a phone. */
	.tip {
		position: absolute;
		z-index: 5;
		top: 100%;
		display: none;
		padding-top: 8px;
		transition: display 0.16s allow-discrete;
	}
	.tip.shown {
		display: block;
	}
	.bubble {
		position: relative;
		display: block;
		padding: 6px 10px;
		border-radius: 8px;
		background: var(--text);
		color: var(--surface);
		font-size: var(--text-caption);
		line-height: 1.45;
		font-weight: 500;
		white-space: nowrap;
		opacity: 0;
		transform: translateY(-6px) scale(0.92);
		transform-origin: var(--arrow) 0;
		transition:
			opacity 0.16s ease,
			transform 0.16s ease;
	}
	.bubble::before {
		content: '';
		position: absolute;
		top: -4px;
		left: var(--arrow);
		width: 8px;
		height: 8px;
		background: inherit;
		border-radius: 2px 0 0 0;
		transform: translateX(-50%) rotate(45deg);
	}
	/* It waits a moment on the way in, so crossing the header opens nothing. */
	.tip.shown .bubble {
		opacity: 1;
		transform: none;
		transition:
			opacity 0.18s ease 0.25s,
			transform 0.32s cubic-bezier(0.16, 1, 0.3, 1) 0.25s;
	}
	@starting-style {
		.tip.shown .bubble {
			opacity: 0;
			transform: translateY(-6px) scale(0.92);
		}
	}
	@media (forced-colors: active) {
		.bubble {
			border: 1px solid;
		}
		.bubble::before {
			display: none;
		}
	}
</style>
