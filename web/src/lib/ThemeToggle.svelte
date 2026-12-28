<script lang="ts">
	// The light and dark switch of the header. It shows the theme on the page (sun
	// or moon) and names what a press does. Until the first press the page follows
	// the system; the theme panel still offers "System" to go back to that. It is
	// not part of the picker: an instance that locks its colour keeps this switch,
	// because light or dark is the reader's comfort, not the brand.
	import Icon from '#lib/Icon.svelte'
	import { t } from '#lib/i18n.svelte.ts'
	import Tooltip from '#lib/Tooltip.svelte'
	import { painted, setThemeMode } from '#lib/theme/theme.svelte.ts'

	let label = $derived(t(painted.dark ? 'themeToLight' : 'themeToDark'))
</script>

<Tooltip text={label}>
	<button
		type="button"
		class="toggle-theme"
		aria-label={label}
		data-testid="theme-toggle"
		onclick={() => setThemeMode(painted.dark ? 'light' : 'dark')}
	>
		<span class="glyph" class:shown={!painted.dark}>
			<Icon name="sun" size={20} />
		</span>
		<span class="glyph" class:shown={painted.dark}>
			<Icon name="moon" size={20} />
		</span>
	</button>
</Tooltip>

<style>
	/* The same box as the theme picker's trigger beside it. */
	.toggle-theme {
		display: inline-grid;
		place-items: center;
		flex: none;
		width: 2.75rem;
		height: 2.75rem;
		padding: 0;
		border: 1px solid var(--control-border);
		border-radius: var(--radius-sm);
		background: var(--surface);
		color: var(--text);
		cursor: pointer;
	}
	@media (hover: hover) {
		.toggle-theme:hover {
			background: var(--surface-sunken);
		}
	}
	.toggle-theme:focus-visible {
		outline: 2px solid var(--brand);
		outline-offset: 2px;
	}
	/* Both glyphs share one cell, so one turns out while the other turns in. */
	.glyph {
		grid-area: 1 / 1;
		display: inline-flex;
		opacity: 0;
		transform: scale(0) rotate(180deg);
		transition:
			opacity 0.2s ease,
			transform 0.2s ease;
	}
	.glyph.shown {
		opacity: 1;
		transform: none;
	}
</style>
