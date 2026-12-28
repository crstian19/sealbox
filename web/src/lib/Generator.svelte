<script lang="ts">
	// A compact generator that sits next to the secret field: pick the kind, set
	// its two options and press the key. The value is drawn in this page from the
	// platform CSPRNG (crypto.getRandomValues) and written into the field; it
	// leaves the browser only if the user creates the link with it.
	import { Select } from '@crstian/aurora-ui'
	import { tick } from 'svelte'
	import { MediaQuery } from 'svelte/reactivity'
	import ActionKey from '#lib/ActionKey.svelte'
	import { focusAfterRender } from '#lib/focus.ts'
	import {
		type ApiKeyFormat,
		clampPasswordLength,
		clampWords,
		generateApiKey,
		generatePassphrase,
		generatePassword,
		type Kind,
		PASSWORD_DEFAULT,
		PASSWORD_MAX,
		PASSWORD_MIN,
		SEPARATORS,
		type Separator,
		WORDS_DEFAULT,
		WORDS_MAX,
		WORDS_MIN,
	} from '#lib/generator.ts'
	import Icon from '#lib/Icon.svelte'
	import { t } from '#lib/i18n.svelte.ts'

	let {
		value = $bindable(''),
		focusTarget,
	}: {
		value?: string
		/** Where focus goes when the Undo key disappears after restoring the text. */
		focusTarget?: () => HTMLElement | null | undefined
	} = $props()

	/** KINDS and FORMATS keep the choice order the two Selects show. */
	const KINDS: Kind[] = ['password', 'passphrase', 'apiKey']
	// On a phone the prefix sits above the control, leaving the full value room
	// inside the card (WCAG 1.4.10).
	const phone = new MediaQuery('(max-width: 639px)')
	const FORMATS: ApiKeyFormat[] = ['base64url', 'hex']

	let kind = $state<Kind>('password')
	let length = $state(PASSWORD_DEFAULT)
	let symbols = $state(true)
	let words = $state(WORDS_DEFAULT)
	let separator = $state<Separator>('-')
	let format = $state<ApiKeyFormat>('base64url')
	// The live region re-announces on every press, so it is cleared first.
	let announcement = $state('')
	// The last value made here, and the text the first press replaced. Both live in
	// this component only: a reload or leaving the page forgets them.
	let generated = $state('')
	let replaced = $state('')
	// Undo is offered while the field still holds the value that replaced a text.
	const canUndo = $derived(replaced !== '' && value === generated)

	// The option labels rebuild on a language switch: t() stays reactive.
	const kindOptions = $derived([
		t('genKindPassword'),
		t('genKindPassphrase'),
		t('genKindKey'),
	])
	const kindLabel = $derived(kindOptions[KINDS.indexOf(kind)] ?? '')
	const separatorOptions = $derived([
		t('genSepDash'),
		t('genSepSpace'),
		t('genSepDot'),
		t('genSepUnderscore'),
	])
	const separatorLabel = $derived(
		separatorOptions[SEPARATORS.indexOf(separator)] ?? '',
	)
	const formatOptions = $derived([t('genFormatBase64'), t('genFormatHex')])
	const formatLabel = $derived(formatOptions[FORMATS.indexOf(format)] ?? '')

	/** chooseKind maps a chosen label back to its kind. */
	function chooseKind(label: string): void {
		const i = kindOptions.indexOf(label)
		if (i >= 0) kind = KINDS[i] ?? 'password'
	}

	/** chooseSeparator maps a chosen label back to its separator. */
	function chooseSeparator(label: string): void {
		const i = separatorOptions.indexOf(label)
		if (i >= 0) separator = SEPARATORS[i] ?? '-'
	}

	/** chooseFormat maps a chosen label back to its encoding. */
	function chooseFormat(label: string): void {
		const i = formatOptions.indexOf(label)
		if (i >= 0) format = FORMATS[i] ?? 'base64url'
	}

	/** announce writes one status message, clearing the old one for a frame so
	 * the same words are announced again (WCAG 4.1.3). */
	async function announceTo(text: string): Promise<void> {
		announcement = ''
		await tick()
		announcement = text
	}

	/** onLengthChange clamps a typed length and says when it moved. */
	async function onLengthChange(): Promise<void> {
		const next = clampPasswordLength(length)
		if (next === length) return
		length = next
		await announceTo(t('genLengthAdjusted', { n: next }))
	}

	/** onWordsChange clamps a typed word count and says when it moved. */
	async function onWordsChange(): Promise<void> {
		const next = clampWords(words)
		if (next === words) return
		words = next
		await announceTo(t('genWordsAdjusted', { n: next }))
	}

	/** generate fills the secret field; false puts the aurora key in its failure
	 * state, which only happens if the browser refuses a random source. Several
	 * presses in a row keep the last text the person wrote, not a generated one. */
	async function generate(): Promise<boolean> {
		let next: string
		try {
			next =
				kind === 'password'
					? generatePassword({ length, symbols })
					: kind === 'passphrase'
						? generatePassphrase({ words, separator })
						: generateApiKey(format)
		} catch {
			return false
		}
		if (value !== generated) replaced = value
		generated = next
		value = next
		return true
	}

	/** undo puts the person's text back exactly and removes the key, moving focus
	 * back to the field whose value just changed. */
	async function undo(): Promise<void> {
		value = replaced
		replaced = ''
		await announceTo(t('genUndone'))
		await focusAfterRender(() => focusTarget?.())
	}
</script>

<div class="gen">
	<div class="row pick-row">
		<div class="pick kind-pick">
			{#if phone.current}
				<span class="field-label kind-prefix">{t('genKind')}</span>
			{/if}
			<!-- The prefix keeps the closed control as wide as the widest row on a
				 wide screen; on a phone it sits above so the value is never cut. -->
			<Select
				label={phone.current ? '' : t('genKind')}
				ariaLabel={phone.current ? t('genKind') : undefined}
				options={kindOptions}
				value={kindLabel}
				onchange={chooseKind}
			/>
		</div>
		<ActionKey label={t('genGenerate')} onrun={generate}>
			{#snippet icon()}<Icon name="sparkles" />{/snippet}
		</ActionKey>
		{#if canUndo}
			<ActionKey label={t('undo')} onrun={undo}>
				{#snippet icon()}<Icon name="undo" />{/snippet}
			</ActionKey>
		{/if}
	</div>

	<div class="row opts">
		{#if kind === 'password'}
			<div class="field">
				<label for="gen-length">{t('genLength')}</label>
				<input
					id="gen-length"
					class="input gen-num"
					type="number"
					inputmode="numeric"
					min={PASSWORD_MIN}
					max={PASSWORD_MAX}
					bind:value={length}
					aria-describedby="gen-length-range"
					onchange={onLengthChange}
				/>
				<p class="hint bounds" id="gen-length-range">
					{t('genRange', { min: PASSWORD_MIN, max: PASSWORD_MAX })}
				</p>
			</div>
			<label class="check">
				<input
					class="toggle toggle-primary"
					type="checkbox"
					bind:checked={symbols}
				/>
				<span>{t('genSymbols')}</span>
			</label>
		{:else if kind === 'passphrase'}
			<div class="field">
				<label for="gen-words">{t('genWords')}</label>
				<input
					id="gen-words"
					class="input gen-num"
					type="number"
					inputmode="numeric"
					min={WORDS_MIN}
					max={WORDS_MAX}
					bind:value={words}
					aria-describedby="gen-words-range"
					onchange={onWordsChange}
				/>
				<p class="hint bounds" id="gen-words-range">
					{t('genRange', { min: WORDS_MIN, max: WORDS_MAX })}
				</p>
			</div>
			<div class="pick">
				<Select
					label={t('genSeparator')}
					options={separatorOptions}
					value={separatorLabel}
					onchange={chooseSeparator}
				/>
			</div>
		{:else}
			<div class="pick">
				<Select
					label={t('genFormat')}
					options={formatOptions}
					value={formatLabel}
					onchange={chooseFormat}
				/>
			</div>
		{/if}
	</div>

	<p class="sr-only" role="status">{announcement}</p>
</div>

<style>
	.gen {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: var(--space-3) var(--space-5);
		min-width: 0;
	}
	.row {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: var(--space-2) var(--space-3);
		min-width: 0;
	}
	/* On a phone the keys go under the choice in every language. A key that just
	 * fits beside it wraps for a moment while its width springs, and the whole
	 * page jumps. */
	@media (max-width: 639px) {
		.pick-row .pick {
			flex-basis: 100%;
		}
	}
	.opts {
		gap: var(--space-2) var(--space-4);
	}
	.pick {
		min-width: 0;
	}
	.kind-pick {
		display: grid;
		gap: var(--space-2);
		justify-items: start;
	}
	.kind-prefix {
		margin-bottom: 0;
	}
	/* aurora measures its Select in pixels. On a phone a long translated
	 * label and value can be wider than the card, so the control and its tray
	 * are clamped to the row and the open tray aligns with the trigger. */
	@media (max-width: 639px) {
		.pick {
			max-width: 100%;
		}
		.pick :global(.px),
		.pick :global(.tray) {
			max-width: 100%;
		}
		.pick :global(.tray) {
			/* !important: the library sets the tray offset inline, so the clamped phone layout overrides it */
			left: 0 !important;
		}
	}
	.field {
		display: flex;
		align-items: center;
		gap: var(--space-2);
		min-width: 0;
		font-size: var(--text-label);
		line-height: 1.4;
		color: var(--text-muted);
	}
	.field .bounds {
		margin-top: 0;
		white-space: nowrap;
		scroll-margin-bottom: 1rem;
	}
	/* As tall and as round as the aurora controls it shares the row with. The
	 * browser's own stepper is dropped: it pushes the number off centre. */
	.gen-num {
		width: 4.5rem;
		height: 54px;
		border-radius: 12px;
		appearance: textfield;
		text-align: center;
		font-variant-numeric: tabular-nums;
	}
	.gen-num::-webkit-inner-spin-button,
	.gen-num::-webkit-outer-spin-button {
		appearance: none;
		margin: 0;
	}
	.check {
		display: inline-flex;
		align-items: center;
		gap: var(--space-2);
		min-height: 2.75rem;
		font-size: var(--text-label);
		line-height: 1.4;
		font-weight: 500;
		color: var(--text-muted);
		cursor: pointer;
	}
	.check .toggle {
		flex: none;
	}
	/* daisyUI's checked track is base-100, invisible on the card: paint the on
	 * state with the brand, as the password switch does. */
	.check .toggle:checked {
		background-color: var(--brand);
		border-color: var(--brand);
		--input-color: var(--brand-contrast);
	}
</style>
