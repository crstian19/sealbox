<script lang="ts">
	// The sealbox mark. The header variants render inline from the approved path
	// data so the flipper can follow the theme's primary colour while the body
	// stays the kit's neutral ink or paper for the painted polarity. The footer
	// tile is an app icon and keeps loading the static file: at that size the
	// illustration is not legible on its own.
	import { logoFile, logoWidth, type Variant } from '#lib/logo.ts'
	import {
		BODY_INK,
		BODY_PAPER,
		BODY_PATH,
		FLIPPER_PATH,
		INNER_TRANSFORM,
		LOCKUP_TRANSFORM,
		LOCKUP_VIEWBOX,
		SYMBOL_TRANSFORM,
		SYMBOL_VIEWBOX,
		WORDMARK_PATH,
		WORDMARK_TRANSFORM,
	} from '#lib/logo-paths.ts'
	import { painted } from '#lib/theme/theme.svelte.ts'

	let {
		variant = 'symbol',
		height = 22,
	}: { variant?: Variant; height?: number } = $props()

	let width = $derived(logoWidth(variant, height))
	let ink = $derived(painted.dark ? BODY_PAPER : BODY_INK)
	let viewBox = $derived(variant === 'lockup' ? LOCKUP_VIEWBOX : SYMBOL_VIEWBOX)
	let transform = $derived(
		variant === 'lockup' ? LOCKUP_TRANSFORM : SYMBOL_TRANSFORM,
	)
</script>

{#if variant === 'tile'}
	<img
		src={logoFile('tile', painted.dark)}
		{width}
		{height}
		alt=""
		aria-hidden="true"
	/>
{:else}
	<svg
		xmlns="http://www.w3.org/2000/svg"
		{viewBox}
		{width}
		{height}
		aria-hidden="true"
		focusable="false"
		data-logo={variant}
	>
		<g {transform}>
			<g transform={INNER_TRANSFORM}>
				<path data-part="body" fill={ink} d={BODY_PATH} />
				<path
					data-part="flipper"
					style:fill={'var(--color-primary)'}
					d={FLIPPER_PATH}
				/>
			</g>
		</g>
		{#if variant === 'lockup'}
			<path
				data-part="wordmark"
				fill={ink}
				transform={WORDMARK_TRANSFORM}
				d={WORDMARK_PATH}
			/>
		{/if}
	</svg>
{/if}

<style>
	/* Tailwind's preflight caps images at their container and lets their
	 * height follow the ratio; the inline svg needs the same rule so the
	 * header lockup can shrink on a 320px phone without overflowing. */
	svg {
		max-width: 100%;
		height: auto;
	}
</style>
