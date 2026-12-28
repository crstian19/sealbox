<script lang="ts">
	import { ConfirmSheet } from '@crstian/aurora-ui'
	import { onMount } from 'svelte'
	import ActionKey from '#lib/ActionKey.svelte'
	import { deleteFailure, rateLimitMessage } from '#lib/errors.ts'
	import { focusAfterRender } from '#lib/focus.ts'
	import Icon from '#lib/Icon.svelte'
	import { formatDateTime, t } from '#lib/i18n.svelte.ts'
	import {
		Backend,
		burn,
		fetchStatus,
		Network,
		openedLabel,
		parseKey,
		RateLimited,
		reloadOnFragmentChange,
		type Status,
		takeFragment,
	} from '#lib/sealbox.ts'
	import { setTitle } from '#lib/title.svelte.ts'
	import { page } from '$app/state'

	const id = page.params.id ?? ''
	let token: Uint8Array | null = null
	let status = $state<Status | null>(null)
	let loading = $state(true)
	let attempted = false
	let gone = $state(false)
	// No key in the address: the page was reloaded after it read the link.
	let reopen = $state(false)
	let error = $state('')
	let heading = $state<HTMLHeadingElement>()
	// A delete failure belongs to the sheet's own live region, never repeated in
	// the page alert (one live region per message).
	let deleteError = $state('')

	onMount(() => {
		// Opening the same link again in this tab only changes the fragment:
		// start over so it is read again.
		const stop = reloadOnFragmentChange()
		const fragment = takeFragment()
		if (!fragment) {
			reopen = true
			loading = false
			return stop
		}
		token = parseKey(fragment)
		if (!token) {
			gone = true
			loading = false
			return stop
		}
		load()
		return stop
	})

	// The document title says what this page is (WCAG 2.4.2), in the current
	// language: the status card or the invalid-link card.
	// oxlint-disable-next-line no-restricted-globals -- the document title follows the page state and the language; the layout renders it into <title>.
	$effect(() => {
		setTitle(
			gone ? t('goneTitle') : reopen ? t('reopenTitle') : t('manageHeading'),
		)
	})

	/** load fetches the status; false keeps the retry key in its failure state
	 * and the inline error explains why. A retry after the first attempt keeps the
	 * card mounted so the key can show its own progress. */
	async function load(): Promise<boolean> {
		if (!token) return false
		if (!attempted) loading = true
		error = ''
		try {
			status = await fetchStatus(id, token)
			return true
		} catch (err) {
			if (err instanceof RateLimited) error = rateLimitMessage(err.retryAfter)
			else if (err instanceof Backend) error = t('backendDown')
			else if (err instanceof Network) error = t('networkDown')
			else gone = true
			return false
		} finally {
			attempted = true
			loading = false
		}
	}

	/** refresh re-loads the status: false marks the failure so the button can
	 * offer the reason; the inline error keeps the detail. */
	async function refresh(): Promise<boolean> {
		return load()
	}

	/** doBurn deletes the secret; it runs only after the ConfirmSheet hold
	 * completed, so a stray click can never burn by accident. It returns the
	 * outcome so the sheet waits and leaves only when it worked. */
	async function doBurn(): Promise<boolean> {
		if (!token) return false
		deleteError = ''
		try {
			await burn(id, token)
			await load()
			// The sheet leaves once the burn works, so the heading takes focus
			// and the state badge announces Deleted (WCAG 2.4.3, 4.1.3).
			void focusAfterRender(() => heading)
			return true
		} catch (err) {
			deleteError = deleteFailure(err)
			return false
		}
	}

	/** stateBadge returns the badge text for the current status. A secret that
	 * was opened but still has views left shows 'Opened · N views left' instead
	 * of 'Not opened yet'. */
	const stateBadge = (): string => {
		if (!status) return ''
		const opened = openedLabel(status)
		if (opened) return opened
		const labels: Record<Status['state'], () => string> = {
			pending: () => t('statePending'),
			ready: () => t('stateReady'),
			read: () => t('stateRead'),
			burned: () => t('stateBurned'),
			expired: () => t('stateExpired'),
		}
		return labels[status.state]()
	}
	const fmt = (d: Date | null) => (d ? formatDateTime(d) : t('never'))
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

<svelte:head>
	<meta name="robots" content="noindex" />
</svelte:head>

{#if gone}
	<section class="card flow appear" aria-labelledby="gone-title">
		<h1 id="gone-title">{t('goneTitle')}</h1>
		<p class="lead">{t('manageGone')}</p>
		<a class="cta" href="/">{t('createTitle')}</a>
	</section>
{:else if reopen}
	<section class="card flow appear" aria-labelledby="reopen-title">
		<h1 id="reopen-title">{t('reopenTitle')}</h1>
		<p class="lead">{t('reopenPrivateLead')}</p>
	</section>
{:else if loading && !status}
	<section class="card loading appear" aria-live="polite">
		<span class="spinner" aria-hidden="true"></span>{t('checking')}
	</section>
{:else if status}
	<section class="card flow appear" aria-labelledby="manage-title">
		<div class="head">
			<h1 id="manage-title" tabindex="-1" bind:this={heading}>
				{t('manageHeading')}
			</h1>
			<span class="badge badge-soft" data-state={status.state} role="status">
				{stateBadge()}
			</span>
		</div>

		<dl class="facts tabular">
			{#if status.state !== 'burned'}
				<div>
					<dt>{t('viewsLeft')}</dt>
					<dd>{status.viewsLeft} / {status.viewsTotal}</dd>
				</div>
			{/if}
			<div>
				<dt>{t('firstOpened')}</dt>
				<dd>{fmt(status.firstReadAt)}</dd>
			</div>
			<div>
				<dt>{t('created')}</dt>
				<dd>{fmt(status.createdAt)}</dd>
			</div>
			<div>
				<dt>{t('expires')}</dt>
				<dd>{fmt(status.expiresAt)}</dd>
			</div>
			{#if status.burnedAt}
				<div>
					<dt>{t('deletedAt')}</dt>
					<dd>{fmt(status.burnedAt)}</dd>
				</div>
			{/if}
		</dl>

		{#if error}
			<p class="alert alert-error alert-soft" role="alert">
				<Icon name="alert" />{error}
			</p>
		{/if}

		<div class="actions">
			<ActionKey
				label={t('refresh')}
				savingLabel={t('checking')}
				savedLabel={t('refreshSaved')}
				failedLabel={t('refreshFailed')}
				retryLabel={t('tryAgain')}
				onrun={refresh}
			>
				{#snippet icon()}<Icon name="refresh" />{/snippet}
			</ActionKey>
			{#if canBurn}
				<ConfirmSheet
					label={t('deleteNow')}
					title={t('deleteConfirm')}
					message=""
					holdLabel={t('holdToDelete')}
					holdHint={t('holdHint')}
					armedLabel={t('pressAgainToDelete')}
					doneLabel={t('stateBurned')}
					pendingLabel={t('deleting')}
					failedLabel={deleteError || t('deleteFailed')}
					cancelLabel={t('cancel')}
					onleave={doBurn}
					contained
					modal
				>
					{#snippet icon()}<Icon name="trash" />{/snippet}
				</ConfirmSheet>
			{/if}
		</div>
	</section>
{:else}
	<section class="card flow appear" aria-labelledby="manage-retry-title">
		<div class="head">
			<h1 id="manage-retry-title">{t('manageHeading')}</h1>
		</div>
		{#if error}
			<p class="alert alert-error alert-soft" role="alert">
				<Icon name="alert" />{error}
			</p>
		{/if}
		<div class="actions">
			<ActionKey
				label={t('tryAgain')}
				savingLabel={t('checking')}
				failedLabel={t('refreshFailed')}
				retryLabel={t('tryAgain')}
				onrun={refresh}
			>
				{#snippet icon()}<Icon name="refresh" />{/snippet}
			</ActionKey>
		</div>
	</section>
{/if}

<style>
	.loading {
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
	/* daisyUI draws the badge; only the per-state colour is ours. */
	.badge {
		font-size: var(--text-caption);
		font-weight: 500;
	}
	.badge[data-state='ready'] {
		color: var(--brand-text);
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
		border: 1px solid var(--line);
		border-radius: var(--radius-sm);
		overflow: hidden;
	}
	.facts div {
		padding: 12px 14px;
		border-bottom: 1px solid var(--line);
	}
	.facts div:nth-child(odd) {
		border-right: 1px solid var(--line);
	}
	/* The last row sits on the panel's own border. */
	.facts div:last-child,
	.facts div:nth-last-child(2):nth-child(odd) {
		border-bottom: 0;
	}
	dt {
		font-size: var(--text-caption);
		line-height: 1.45;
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
			border-bottom: 1px solid var(--line);
		}
	}
	.actions {
		display: flex;
		gap: var(--space-3);
		flex-wrap: wrap;
		align-items: center;
	}
</style>
