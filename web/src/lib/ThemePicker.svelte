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
	import Tooltip from '#lib/Tooltip.svelte'
	import { PRESETS } from '#lib/theme/presets.ts'
	import { THEME_STYLES, type ThemeStyle } from '#lib/theme/styles.ts'
	import {
		activeSeed,
		brandSeedForSwatch,
		MODES,
		setThemeMode,
		setThemeSeed,
		setThemeStyle,
		type ThemeMode,
		theme,
	} from '#lib/theme/theme.svelte.ts'

	const PANEL_ID = 'theme-panel'

	const MODE_LABELS: Record<ThemeMode, Key> = {
		light: 'themeLight',
		dark: 'themeDark',
		system: 'themeSystem',
	}

	const STYLE_LABELS: Record<ThemeStyle, Key> = {
		neutral: 'themeNeutral',
		material: 'themeMaterial',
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

	/** styleOptions and styleIndex drive the style SegmentedControl. */
	const styleOptions = $derived(
		THEME_STYLES.map((style) => t(STYLE_LABELS[style])),
	)
	const styleIndex = $derived(THEME_STYLES.indexOf(theme.style))
	/** chooseStyle maps the style row back to the stored style. */
	function chooseStyle(index: number): void {
		const style = THEME_STYLES[index]
		if (style) setThemeStyle(style)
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
				panelEl
					?.querySelector<HTMLElement>('button, input, [tabindex]')
					?.focus()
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

	/** onPanelFocusOut closes the panel as soon as focus moves out of it, so an
	 * open popover never stays on top of the next control (WCAG 2.4.11). */
	function onPanelFocusOut(event: FocusEvent): void {
		const next = event.relatedTarget as Node | null
		if (next && panelEl?.contains(next)) return
		if (panelEl?.matches(':popover-open')) panelEl.hidePopover()
	}
</script>

{#if brandingData.themePicker}
	<div class="picker">
		<Tooltip text={t('theme')} disabled={open}>
			<button
				type="button"
				class="trigger"
				bind:this={triggerEl}
				popovertarget={PANEL_ID}
				aria-label={t('theme')}
				aria-expanded={open}
				aria-controls={PANEL_ID}
				data-testid="theme-picker"
			>
				<span class="dot" aria-hidden="true"></span>
			</button>
		</Tooltip>

		<div
			id={PANEL_ID}
			popover="auto"
			role="dialog"
			bind:this={panelEl}
			ontoggle={onToggle}
			onfocusout={onPanelFocusOut}
			class="panel"
			aria-label={t('theme')}
			data-testid="theme-panel"
		>
			{#if open}
				<div class="group">
					<p class="group-label" id="theme-presets-label">
						{t('themePresets')}
					</p>
					<div
						class="swatches"
						role="group"
						aria-labelledby="theme-presets-label"
					>
						{#each PRESETS as preset (preset.id)}
							<button
								type="button"
								class="swatch"
								style:background={preset.seed ?? brandSeedForSwatch()}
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

				<div class="group style-group">
					<p class="group-label">{t('themeStyle')}</p>
					<SegmentedControl
						options={styleOptions}
						selected={styleIndex}
						label={t('themeStyle')}
						onchange={chooseStyle}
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
		min-width: 2.75rem;
		min-height: 2.75rem;
		padding: 0;
		border: 1px solid var(--control-border);
		border-radius: var(--radius-sm);
		background: var(--surface);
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
		width: 1.125rem;
		height: 1.125rem;
		border-radius: 50%;
		background: var(--theme-seed, var(--brand));
		box-shadow: inset 0 0 0 1px var(--control-border);
	}
	/* Top layer: the browser anchors it to nothing, so the panel sits under
	 * the header corner the trigger lives in, clear of the card below. */
	.panel {
		position: fixed;
		inset: auto;
		top: 76px;
		right: clamp(1rem, 3vw, 2rem);
		margin: 0;
		width: min(340px, calc(100vw - 2rem));
		padding: var(--space-4);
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
		margin: 0 0 var(--space-2);
		font-size: var(--text-caption);
		line-height: 1.4;
		font-weight: 600;
		letter-spacing: 0.02em;
		text-transform: uppercase;
		color: var(--text-muted);
	}
	.swatches {
		display: grid;
		grid-template-columns: repeat(auto-fit, minmax(2.75rem, 1fr));
		gap: var(--space-2);
	}
	.swatch {
		width: 100%;
		min-width: 2.75rem;
		aspect-ratio: 1;
		border: 0;
		border-radius: 50%;
		cursor: pointer;
		box-shadow: inset 0 0 0 1px var(--control-border);
	}
	.swatch[aria-pressed='true'] {
		box-shadow:
			inset 0 0 0 1px var(--control-border),
			0 0 0 2px var(--surface),
			0 0 0 3px var(--selection-ring, var(--text));
	}
	.style-group {
		margin-top: var(--space-4);
	}
	.custom {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: var(--space-3);
		margin-top: var(--space-4);
	}
	.custom .group-label {
		margin: 0;
	}
	.colour {
		width: 3.5rem;
		min-height: 2.75rem;
		height: 2.75rem;
		padding: 2px;
		border: 1px solid var(--control-border);
		border-radius: 8px;
		background: var(--surface);
		cursor: pointer;
	}
	@media (max-width: 639px) {
		.panel {
			top: 76px;
			right: 1rem;
		}
	}
	@media (max-width: 519px) {
		.panel {
			top: 124px;
		}
	}
	/* The swatches are colour samples and the dot marks the seed: forced
	 * colours must not paint them away (WCAG 1.4.11). */
	@media (forced-colors: active) {
		.swatch,
		.dot {
			forced-color-adjust: none;
			border: 1px solid var(--control-border);
		}
	}
</style>
