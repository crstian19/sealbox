<script lang="ts">
import { CopyButton } from '@crstian/aurora-ui'
import { t } from './i18n.svelte'

let {
	label,
	value,
	primary = false,
	id,
}: { label: string; value: string; primary?: boolean; id: string } = $props()
let copied = $state(false)
let timer: ReturnType<typeof setTimeout> | undefined

/** oncopy runs after CopyButton wrote (or tried to) the clipboard: it
 * keeps the sr-only status and, when the clipboard API is entirely
 * absent, selects the value so the user can copy by hand. */
async function oncopy() {
	copied = true
	clearTimeout(timer)
	timer = setTimeout(() => (copied = false), 1800)
	if (!navigator.clipboard) {
		const input = document.getElementById(id) as HTMLInputElement | null
		input?.select()
	}
}
</script>

<div class="field">
	<label for={id}>{label}</label>
	<div class="row" class:primary>
		<input class="input" {id} readonly {value} spellcheck="false" onfocus={(e) => e.currentTarget.select()} />
		<CopyButton {value} showValue={false} label={t('copy')} copiedLabel={t('copied')} oncopy={oncopy} />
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
		align-items: center;
		gap: 8px;
	}
	input {
		flex: 1;
		min-width: 0;
		min-height: 54px;
		border: 1px solid var(--line);
		border-radius: var(--radius-sm);
		background: var(--surface);
		padding: 10px 12px;
		font-family: var(--font-mono);
		font-size: 13px;
		color: var(--text);
		text-overflow: ellipsis;
	}
	@media (hover: hover) {
		input:hover:not(:focus-visible) {
			border-color: var(--line-strong);
		}
	}
	input:focus-visible {
		outline: none;
		border-color: var(--brand);
		box-shadow: 0 0 0 3px var(--brand-soft);
	}
	.primary {
		--aurora-fill: var(--brand);
		--aurora-fill-hover: var(--brand-hover);
		--aurora-ink: var(--brand-contrast);
		--aurora-edge: var(--brand);
	}
	.primary input {
		border-color: var(--brand);
	}
	.primary input:focus-visible {
		border-color: var(--brand);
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
