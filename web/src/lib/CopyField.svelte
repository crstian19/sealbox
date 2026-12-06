<script lang="ts">
import Icon from './Icon.svelte'
import { t } from './i18n.svelte'

let {
	label,
	value,
	primary = false,
	id,
}: { label: string; value: string; primary?: boolean; id: string } = $props()
let copied = $state(false)
let timer: ReturnType<typeof setTimeout> | undefined

async function copy() {
	try {
		await navigator.clipboard.writeText(value)
	} catch {
		// Clipboard blocked: select the text so the user can copy by hand.
		const input = document.getElementById(id) as HTMLInputElement | null
		input?.select()
		return
	}
	copied = true
	clearTimeout(timer)
	timer = setTimeout(() => (copied = false), 1800)
}
</script>

<div class="field">
	<label for={id}>{label}</label>
	<div class="row" class:primary>
		<input {id} readonly {value} spellcheck="false" onfocus={(e) => e.currentTarget.select()} />
		<button type="button" onclick={copy} aria-label={`${t('copy')}: ${label}`}>
			<Icon name={copied ? 'check' : 'copy'} />
			<span>{copied ? t('copied') : t('copy')}</span>
		</button>
	</div>
	<span class="sr-only" role="status">{copied ? t('copied') : ''}</span>
</div>

<style>
	.field {
		display: grid;
		gap: 6px;
	}
	label {
		font-size: 13px;
		font-weight: 500;
		color: var(--text-muted);
	}
	.row {
		display: flex;
		border: 1px solid var(--border);
		border-radius: var(--radius-sm);
		background: var(--surface-sunken);
		overflow: hidden;
		transition: border-color 0.15s ease;
	}
	.row:focus-within {
		border-color: var(--border-strong);
	}
	input {
		flex: 1;
		min-width: 0;
		border: 0;
		background: transparent;
		padding: 10px 12px;
		font-family: var(--font-mono);
		font-size: 13px;
		color: var(--text);
		text-overflow: ellipsis;
	}
	input:focus-visible {
		outline: none;
	}
	button {
		display: inline-flex;
		align-items: center;
		gap: 6px;
		border: 0;
		border-left: 1px solid var(--border);
		background: var(--surface);
		padding: 0 14px;
		font-size: 13px;
		font-weight: 500;
		cursor: pointer;
		transition: background-color 0.15s ease;
	}
	@media (hover: hover) {
		button:hover {
			background: var(--surface-sunken);
		}
	}
	.primary button {
		background: var(--brand);
		color: var(--brand-contrast);
		border-left-color: var(--brand);
	}
	@media (hover: hover) {
		.primary button:hover {
			background: var(--brand-hover);
		}
	}
	.sr-only {
		position: absolute;
		width: 1px;
		height: 1px;
		overflow: hidden;
		clip: rect(0 0 0 0);
		white-space: nowrap;
	}
</style>
