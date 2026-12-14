<script lang="ts">
// A compact generator that sits next to the secret field: pick the kind, set
// its two options and press the key. The value is drawn in this page from the
// platform CSPRNG (crypto.getRandomValues) and written into the field; it
// leaves the browser only if the user creates the link with it.
import { Select } from '@crstian/aurora-ui'
import { tick } from 'svelte'
import ActionKey from '#lib/ActionKey.svelte'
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
import { t } from '#lib/i18n.svelte.ts'

let { value = $bindable('') }: { value?: string } = $props()

/** KINDS and FORMATS keep the choice order the two Selects show. */
const KINDS: Kind[] = ['password', 'passphrase', 'apiKey']
const FORMATS: ApiKeyFormat[] = ['base64url', 'hex']

let kind = $state<Kind>('password')
let length = $state(PASSWORD_DEFAULT)
let symbols = $state(true)
let words = $state(WORDS_DEFAULT)
let separator = $state<Separator>('-')
let format = $state<ApiKeyFormat>('base64url')
// The live region re-announces on every press, so it is cleared first.
let announcement = $state('')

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

/** generate fills the secret field; false puts the aurora key in its failure
 * state, which only happens if the browser refuses a random source. */
async function generate(): Promise<boolean> {
	try {
		value =
			kind === 'password'
				? generatePassword({ length, symbols })
				: kind === 'passphrase'
					? generatePassphrase({ words, separator })
					: generateApiKey(format)
	} catch {
		return false
	}
	announcement = ''
	await tick()
	announcement = t('genDone')
	return true
}
</script>

<div class="gen">
	<div class="row">
		<div class="pick">
			<!-- The prefix keeps the closed control as wide as the widest row, so
				the open list stays inside the card on a narrow phone. -->
			<Select
				label={t('genKind')}
				options={kindOptions}
				value={kindLabel}
				onchange={chooseKind}
			/>
		</div>
		<ActionKey label={t('genGenerate')} onrun={generate} />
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
					onchange={() => (length = clampPasswordLength(length))}
				/>
			</div>
			<label class="check">
				<input class="toggle toggle-primary" type="checkbox" bind:checked={symbols} />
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
					onchange={() => (words = clampWords(words))}
				/>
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
		align-items: flex-end;
		gap: var(--space-3) var(--space-5);
		min-width: 0;
		/* An open list drops over the options row and the field below it, so
		 * this block paints above the rest of the form. */
		position: relative;
		z-index: 2;
	}
	.row {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: var(--space-2) var(--space-3);
		min-width: 0;
	}
	.opts {
		gap: var(--space-2) var(--space-4);
	}
	/* An aurora Select isolates its own stacking context, so the element
	 * around it carries the order: the open list drops over the key beside it
	 * and over the options row below, instead of under them. */
	.pick {
		position: relative;
		z-index: 1;
		min-width: 0;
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
			/* biome-ignore lint/complexity/noImportantStyles: the library sets the tray offset inline, so the clamped phone layout overrides it */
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
	.gen-num {
		width: 5rem;
		min-height: 2.75rem;
		text-align: center;
		font-variant-numeric: tabular-nums;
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
