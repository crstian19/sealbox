<script lang="ts">
import { CopyButton } from '@crstian/aurora-ui'
import { copyFailedLabel } from './clipboard.ts'
import { t } from './i18n.svelte'

let {
	label,
	value,
	primary = false,
	id,
	oncopied,
}: {
	label: string
	value: string
	primary?: boolean
	id: string
	/** Runs once the value is really on the clipboard. */
	oncopied?: () => void
} = $props()
let copied = $state(false)
let timer: ReturnType<typeof setTimeout> | undefined

/** oncopy runs after CopyButton wrote (or tried to) the clipboard: a copy
 * that worked is announced and counts for the guard; a refused one selects
 * the field so the reader can copy it by hand. */
function oncopy(_value: string, ok: boolean) {
	copied = ok
	clearTimeout(timer)
	if (!ok) {
		const input = document.getElementById(id) as HTMLInputElement | null
		input?.focus()
		input?.select()
		return
	}
	timer = setTimeout(() => (copied = false), 1800)
	oncopied?.()
}

/** onManualCopy counts Ctrl+C on the whole value like the copy key. */
function onManualCopy(e: ClipboardEvent & { currentTarget: HTMLInputElement }) {
	const { selectionStart, selectionEnd } = e.currentTarget
	if (selectionStart === 0 && selectionEnd === value.length) oncopied?.()
}
</script>

<div class="field">
	<label for={id}>{label}</label>
	<div class="row" class:primary>
		<input class="input" {id} readonly {value} spellcheck="false" onfocus={(e) => e.currentTarget.select()} oncopy={onManualCopy} />
		<CopyButton {value} showValue={false} label={t('copy')} ariaLabel={`${t('copy')}: ${label}`} copiedLabel={t('copied')} failedLabel={copyFailedLabel()} oncopy={oncopy} />
	</div>
	<span class="sr-only" role="status">{copied ? t('copied') : ''}</span>
</div>

<style>
	.field {
		display: grid;
		gap: var(--space-2);
	}
	label {
		font-size: var(--text-label);
		line-height: 1.4;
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
		min-height: 3.25rem;
		border: 1px solid var(--control-border);
		border-radius: var(--radius-sm);
		background: var(--surface);
		padding: var(--space-3);
		font-family: var(--font-mono);
		font-size: var(--text-body);
		color: var(--text);
		text-overflow: ellipsis;
	}
	@media (hover: hover) {
		input:hover:not(:focus-visible) {
			border-color: var(--text-muted);
		}
	}
	input:focus-visible {
		outline: 2px solid var(--brand);
		outline-offset: 2px;
		border-color: var(--brand);
	}
	/* A refused copy takes the plain key: its message is drawn in the danger
	 * colour, which cannot be read on the brand. */
	.primary:not(:has(:global(.ck.err))) {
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
</style>
