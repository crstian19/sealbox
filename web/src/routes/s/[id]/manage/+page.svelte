<script lang="ts">
import { ConfirmSheet } from '@crstian/aurora-ui'
import { onDestroy, onMount } from 'svelte'
import { decode } from '#lib/crypto/index.ts'
import Icon from '#lib/Icon.svelte'
import { t } from '#lib/i18n.svelte.ts'
import {
	burn,
	fetchStatus,
	RateLimited,
	type Status,
	takeFragment,
} from '#lib/sealbox.ts'
import { page } from '$app/state'

const id = page.params.id ?? ''
let token: Uint8Array | null = null
let status = $state<Status | null>(null)
let loading = $state(true)
let gone = $state(false)
let error = $state('')
let burning = $state(false)

onMount(() => {
	// Opening the same link again in this tab only changes the fragment,
	// which does not reload the page: start over so it is read again.
	const restart = () => location.reload()
	window.addEventListener('hashchange', restart)
	const f = takeFragment().replace(/^1\./, '')
	try {
		token = /^[A-Za-z0-9_-]{43}$/.test(f) ? decode(f) : null
	} catch {
		token = null
	}
	if (!token) {
		gone = true
		loading = false
		return
	}
	load()
})

async function load() {
	if (!token) return
	loading = true
	error = ''
	try {
		status = await fetchStatus(id, token)
	} catch (err) {
		if (err instanceof RateLimited) error = t('tooMany', { s: err.retryAfter })
		else gone = true
	} finally {
		loading = false
	}
}

/** refresh re-loads the status: false marks the failure so the button can
 * offer the reason; the inline error keeps the detail. */
async function refresh(): Promise<boolean> {
	await load()
	return !gone && error === ''
}

// The refresh button shows its own feedback (like the old ActionButton):
// idle, saving, a short 'Updated' or a 'Refresh failed' until the next try.
let refreshState = $state<'idle' | 'saving' | 'saved' | 'failed'>('idle')
let refreshTimer: ReturnType<typeof setTimeout> | undefined

async function onRefresh() {
	if (refreshState === 'saving') return
	clearTimeout(refreshTimer)
	refreshState = 'saving'
	const ok = await refresh()
	refreshState = ok ? 'saved' : 'failed'
	refreshTimer = setTimeout(() => (refreshState = 'idle'), 1800)
}

onDestroy(() => clearTimeout(refreshTimer))

/** doBurn deletes the secret; it runs only after the ConfirmSheet hold
 * completed, so a stray click can never burn by accident. */
async function doBurn() {
	if (!token) return
	burning = true
	try {
		await burn(id, token)
		await load()
	} catch (err) {
		error =
			err instanceof RateLimited
				? t('tooMany', { s: err.retryAfter })
				: t('createFailed')
	} finally {
		burning = false
	}
}

/** stateBadge returns the badge text for the current status. A secret that
 * was opened but still has views left shows 'Opened · N views left' instead
 * of 'Not opened yet'. */
const stateBadge = (): string => {
	if (!status) return ''
	if (
		status.state === 'ready' &&
		status.firstReadAt !== null &&
		status.viewsLeft > 0
	) {
		return status.viewsLeft === 1
			? t('stateOpenedView')
			: t('stateOpenedViews', { n: status.viewsLeft })
	}
	if (consumed) return t('stateReadGone')
	const labels: Record<Status['state'], () => string> = {
		pending: () => t('statePending'),
		ready: () => t('stateReady'),
		read: () => t('stateRead'),
		burned: () => t('stateBurned'),
		expired: () => t('stateExpired'),
	}
	return labels[status.state]()
}
const fmt = (d: Date | null) =>
	d
		? new Intl.DateTimeFormat(undefined, {
				dateStyle: 'medium',
				timeStyle: 'short',
			}).format(d)
		: t('never')
// A secret with no views left is already gone from the server (spec §6.1):
// offering to delete it would contradict what the reader was told.
let consumed = $derived(
	status !== null && status.state === 'read' && status.viewsLeft === 0,
)
let canBurn = $derived(
	status !== null &&
		!consumed &&
		(status.state === 'ready' ||
			status.state === 'pending' ||
			status.state === 'read'),
)
</script>

<svelte:head><meta name="robots" content="noindex" /></svelte:head>

{#if gone}
	<section class="card stack appear" aria-labelledby="gone-title">
		<h1 id="gone-title">{t('goneTitle')}</h1>
		<p class="lead">{t('manageGone')}</p>
		<a class="btn btn-secondary" href="/">{t('createTitle')}</a>
	</section>
{:else if loading && !status}
	<section class="card status appear" aria-live="polite"><span class="spinner" aria-hidden="true"></span>{t('checking')}</section>
{:else if status}
	<section class="card stack appear" aria-labelledby="manage-title">
		<div class="head">
			<h1 id="manage-title">{t('manageHeading')}</h1>
			<span class="badge" data-state={status.state}>{stateBadge()}</span>
		</div>

		<dl class="facts tabular">
			<div><dt>{t('viewsLeft')}</dt><dd>{status.viewsLeft} / {status.viewsTotal}</dd></div>
			<div><dt>{t('firstOpened')}</dt><dd>{fmt(status.firstReadAt)}</dd></div>
			<div><dt>{t('created')}</dt><dd>{fmt(status.createdAt)}</dd></div>
			<div><dt>{t('expires')}</dt><dd>{fmt(status.expiresAt)}</dd></div>
			{#if status.burnedAt}<div><dt>{t('deletedAt')}</dt><dd>{fmt(status.burnedAt)}</dd></div>{/if}
		</dl>

		{#if error}<p class="error" role="alert"><Icon name="alert" />{error}</p>{/if}

		<div class="actions">
			<button
				class="btn btn-secondary"
				type="button"
				onclick={onRefresh}
				aria-busy={refreshState === 'saving'}
			>
				{#if refreshState === 'saving'}
					<span class="spinner" aria-hidden="true"></span>{t('checking')}
				{:else if refreshState === 'saved'}
					<Icon name="check" />{t('refreshSaved')}
				{:else if refreshState === 'failed'}
					<Icon name="alert" />{t('refreshFailed')}
				{:else}
					<Icon name="refresh" />{t('refresh')}
				{/if}
			</button>
			{#if canBurn}
				<ConfirmSheet
					label={t('deleteNow')}
					title={t('deleteConfirm')}
					message=""
					holdLabel={t('holdToDelete')}
					holdHint={t('holdHint')}
					doneLabel={t('stateBurned')}
					cancelLabel={t('cancel')}
					onleave={doBurn}
					contained
				/>
			{/if}
		</div>
	</section>
{/if}

<style>
	.status {
		display: flex;
		align-items: center;
		gap: 10px;
		color: var(--text-muted);
	}
	.head {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 12px;
		flex-wrap: wrap;
	}
	.badge {
		display: inline-flex;
		align-items: center;
		gap: 6px;
		padding: 4px 10px;
		border-radius: 999px;
		font-size: 13px;
		font-weight: 500;
		background: var(--surface-sunken);
		border: 1px solid var(--border);
		color: var(--text-muted);
	}
	.badge::before {
		content: '';
		width: 6px;
		height: 6px;
		border-radius: 50%;
		background: currentColor;
	}
	.badge[data-state='ready'] {
		color: var(--brand);
		background: var(--brand-soft);
		border-color: transparent;
	}
	.badge[data-state='read'] {
		color: var(--success);
	}
	.badge[data-state='burned'],
	.badge[data-state='expired'] {
		color: var(--text-faint);
	}
	.facts {
		display: grid;
		grid-template-columns: repeat(2, minmax(0, 1fr));
		border: 1px solid var(--border);
		border-radius: var(--radius-sm);
		overflow: hidden;
	}
	.facts div {
		padding: 12px 14px;
		border-bottom: 1px solid var(--border);
	}
	.facts div:nth-child(odd) {
		border-right: 1px solid var(--border);
	}
	/* The last row sits on the panel's own border. */
	.facts div:last-child,
	.facts div:nth-last-child(2):nth-child(odd) {
		border-bottom: 0;
	}
	dt {
		font-size: 13px;
		color: var(--text-muted);
	}
	dd {
		margin-top: 2px;
		font-weight: 500;
	}
	@media (max-width: 480px) {
		.facts {
			grid-template-columns: 1fr;
		}
		.facts div:nth-child(odd) {
			border-right: 0;
		}
		.facts div:nth-last-child(2):nth-child(odd) {
			border-bottom: 1px solid var(--border);
		}
	}
	.actions {
		display: flex;
		gap: 10px;
		flex-wrap: wrap;
		align-items: center;
	}
	/*
	 * aurora-ui 0.0.2 hard-codes a log-out glyph on the ConfirmSheet trigger,
	 * which does not read as 'delete'. Until the icon prop lands, mask the
	 * trash icon over it instead (the glyph is 16x16, so is its slot).
	 */
	.actions :global(.key.trigger .icon) {
		background-color: currentColor;
		mask: url("data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 24 24' fill='none' stroke='black' stroke-width='1.5' stroke-linecap='round' stroke-linejoin='round'%3E%3Cpath d='M3 6h18'/%3E%3Cpath d='M8 6V4h8v2'/%3E%3Cpath d='M19 6l-1 14H6L5 6'/%3E%3C/svg%3E") center / 16px 16px no-repeat;
	}
	.actions :global(.key.trigger .icon svg) {
		display: none;
	}
</style>
