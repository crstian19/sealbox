<script lang="ts">
// The Material You picker: one seed colour generates the whole palette. The
// panel is a native popover, so Escape, the light dismiss and the top layer
// come from the platform; the triggers stay ordinary buttons and radios, so
// the keyboard and a screen reader work without a focus trap.
import { SegmentedControl } from '@crstian/aurora-ui'
import { tick } from 'svelte'
import { brandingData } from '#lib/branding.svelte.ts'
import type { Key } from '#lib/i18n/en.ts'
import { t } from '#lib/i18n.svelte.ts'
import { PRESETS } from '#lib/theme/presets.ts'
import {
	activeSeed,
	MODES,
	setThemeMode,
	setThemeSeed,
	type ThemeMode,
	theme,
} from '#lib/theme/theme.svelte.ts'

const PANEL_ID = 'theme-panel'

/** BRAND_SWATCH paints the instance colour the way the trigger dot does: the
 * seed CSS reads back when it is set, else the brand colour. */
const BRAND_SWATCH = 'var(--theme-seed, var(--brand))'

const MODE_LABELS: Record<ThemeMode, Key> = {
	light: 'themeLight',
	dark: 'themeDark',
	system: 'themeSystem',
}

/** seedValue is the colour input value: the chosen seed or the brand one. */
let seedValue = $derived(activeSeed())
/** open follows the native popover: aurora's controls measure their own
 * pixels on mount, and inside a closed popover every measurement is zero. */
let open = $state(false)

/** modeOptions and modeIndex drive aurora's SegmentedControl. */
const modeOptions = $derived(MODES.map((mode) => t(MODE_LABELS[mode])))
const modeIndex = $derived(MODES.indexOf(theme.mode))
/** chooseMode maps the segmented row back to the stored mode. */
function chooseMode(index: number): void {
	const mode = MODES[index]
	if (mode) setThemeMode(mode)
}

// The trigger and the panel elements, for the aria-expanded state and the
// focus handover: opening moves focus into the panel, closing returns it to
// the trigger (WCAG 4.1.2, 2.4.3).
let triggerEl = $state<HTMLButtonElement>()
let panelEl = $state<HTMLDivElement>()

function onToggle(event: ToggleEvent): void {
	open = event.newState === 'open'
	if (open) {
		// The panel content renders once `open` flips; focus its first control
		// after the DOM has it.
		void tick().then(() => {
			panelEl?.querySelector<HTMLElement>('button, input, [tabindex]')?.focus()
		})
	} else if (
		// Close only pulls focus back when it landed nowhere useful: Escape
		// or the removed panel content. A click outside already moved focus
		// on purpose and keeps it.
		document.activeElement === null ||
		document.activeElement === document.body ||
		panelEl?.contains(document.activeElement)
	) {
		triggerEl?.focus()
	}
}
</script>

{#if brandingData.themePicker}
	<div class="picker">
		<button
			type="button"
			class="trigger"
			bind:this={triggerEl}
			popovertarget={PANEL_ID}
			aria-label={t('theme')}
			title={t('theme')}
			aria-expanded={open}
			aria-controls={PANEL_ID}
			data-testid="theme-picker"
		>
			<span class="dot" aria-hidden="true"></span>
		</button>

		<div
			id={PANEL_ID}
			popover="auto"
			role="dialog"
			bind:this={panelEl}
			ontoggle={onToggle}
			class="panel"
			aria-label={t('theme')}
			data-testid="theme-panel"
		>
			{#if open}
			<div class="group">
				<p class="group-label" id="theme-presets-label">
					{t('themePresets')}
				</p>
				<div class="swatches" role="group" aria-labelledby="theme-presets-label">
					{#each PRESETS as preset (preset.id)}
						<button
							type="button"
							class="swatch"
							style:background={preset.seed ?? BRAND_SWATCH}
							aria-label={t(preset.label)}
							title={t(preset.label)}
							aria-pressed={preset.seed === theme.seed}
							data-testid="theme-preset-{preset.id}"
							onclick={() => setThemeSeed(preset.seed)}
						></button>
					{/each}
				</div>
			</div>

			<label class="custom">
				<span class="group-label">{t('themeCustom')}</span>
				<input
					class="colour"
					type="color"
					value={seedValue}
					data-testid="theme-custom"
					oninput={(event) => setThemeSeed(event.currentTarget.value)}
				/>
			</label>

			<div class="group">
				<p class="group-label">{t('themeAppearance')}</p>
				<SegmentedControl
					options={modeOptions}
					selected={modeIndex}
					label={t('themeAppearance')}
					onchange={chooseMode}
					indicator="plain"
				/>
			</div>
			{/if}
		</div>
	</div>
{/if}

<style>
	.picker {
		display: inline-flex;
		align-items: center;
	}
	/* aurora ships no custom-content popover trigger, so the key that opens
	 * the panel is a plain button on the app tokens, not a daisy one. */
	.trigger {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		min-width: 36px;
		min-height: 44px;
		padding: 0 8px;
		border: 0;
		border-radius: var(--radius-sm);
		background: transparent;
		cursor: pointer;
	}
	@media (hover: hover) {
		.trigger:hover {
			background: var(--surface-sunken);
		}
	}
	.trigger:focus-visible {
		outline: 2px solid var(--brand);
		outline-offset: 2px;
	}
	.dot {
		width: 18px;
		height: 18px;
		border-radius: 50%;
		background: var(--theme-seed, var(--brand));
		box-shadow:
			inset 0 0 0 1px oklch(0 0 0 / 0.18),
			0 0 0 3px var(--brand-soft);
	}
	/* Top layer: the browser anchors it to nothing, so the panel sits under
	 * the header corner the trigger lives in, clear of the card below. */
	.panel {
		position: fixed;
		inset: auto;
		top: 70px;
		right: clamp(16px, 3vw, 32px);
		margin: 0;
		width: min(300px, calc(100vw - 32px));
		padding: 14px;
		border: 1px solid var(--line);
		border-radius: var(--radius);
		background: var(--surface);
		color: var(--text);
		box-shadow: var(--shadow-card);
	}
	.panel::backdrop {
		background: transparent;
	}
	.group {
		display: block;
		border: 0;
		margin: 0;
		padding: 0;
	}
	.group-label {
		margin: 0 0 8px;
		font-size: 12px;
		font-weight: 600;
		letter-spacing: 0.02em;
		text-transform: uppercase;
		color: var(--text-faint);
	}
	.swatches {
		display: grid;
		grid-template-columns: repeat(6, 1fr);
		gap: 6px;
	}
	.swatch {
		width: 100%;
		aspect-ratio: 1;
		border: 0;
		border-radius: 50%;
		cursor: pointer;
		box-shadow: inset 0 0 0 1px oklch(0 0 0 / 0.16);
	}
	.swatch[aria-pressed='true'] {
		box-shadow:
			inset 0 0 0 1px oklch(0 0 0 / 0.16),
			0 0 0 2px var(--surface),
			0 0 0 3px var(--text);
	}
	.custom {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 10px;
		margin-top: 14px;
	}
	.custom .group-label {
		margin: 0;
	}
	.colour {
		width: 48px;
		height: 32px;
		padding: 2px;
		border: 1px solid var(--line);
		border-radius: 8px;
		background: var(--surface);
		cursor: pointer;
	}
	@media (max-width: 639px) {
		.panel {
			top: 66px;
			right: 16px;
		}
	}
	/* The header has no room to spare on a 320px phone: the trigger gives
	 * back the pixels the language select needs. */
	@media (max-width: 359px) {
		.trigger {
			min-width: 32px;
			padding: 0 6px;
		}
	}
</style>
