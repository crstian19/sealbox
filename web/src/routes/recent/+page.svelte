<script lang="ts">
	import { onMount, tick } from 'svelte'
	import ActionKey from '#lib/ActionKey.svelte'
	import { decode } from '#lib/crypto/index.ts'
	import { focusAfterRender } from '#lib/focus.ts'
	import Icon from '#lib/Icon.svelte'
	import { formatDateTime, t } from '#lib/i18n.svelte.ts'
	import {
		forget,
		forgetAll,
		listRecent,
		manageTarget,
		type RecentEntry,
		restoreRecent,
	} from '#lib/recent.ts'
	import {
		fetchStatus,
		openedLabel,
		RateLimited,
		type Status,
	} from '#lib/sealbox.ts'
	import { setTitle } from '#lib/title.svelte.ts'

	// The list lives in this browser only: it is read on mount, never rendered on
	// the server, and it holds manage links, which the page says out loud.
	let entries = $state<RecentEntry[]>([])
	let statuses = $state<Record<string, Status>>({})
	let failed = $state<Record<string, boolean>>({})
	let busy = $state(true)
	let heading = $state<HTMLHeadingElement>()
	let list = $state<HTMLUListElement>()
	// The last removed rows and what removed them. They live in this component
	// only: a reload or leaving the page forgets them, and storage is already
	// cleared or shortened as soon as the removal happens.
	let undoEntries = $state<RecentEntry[] | null>(null)
	let undoKind = $state<'remove' | 'clear' | null>(null)
	let announcement = $state('')
	// The undo bar wraps on a narrow phone, so its height is measured and fed to
	// the rows' scroll margin instead of a guessed 6rem.
	let barEl = $state<HTMLDivElement>()
	let barHeight = $state(0)

	const notice = $derived(
		undoKind === 'remove'
			? t('recentRemoved')
			: undoKind === 'clear'
				? t('recentCleared')
				: '',
	)

	onMount(() => {
		entries = listRecent()
		void loadStatuses()
	})

	// The document title names the page (WCAG 2.4.2), in the current language.
	// oxlint-disable-next-line no-restricted-globals -- the document title follows the page state and the language; the layout renders it into <title>.
	$effect(() => {
		setTitle(t('recentTitle'))
	})

	/** loadStatuses asks the live status of every row with its manage token
	 * (§3.7). The rows are asked one at a time and the walk stops at a rate
	 * limit, so a full list never spends the metadata budget in one go. */
	async function loadStatuses() {
		busy = true
		statuses = {}
		failed = {}
		const expired: string[] = []
		let stopped = false
		for (const entry of entries) {
			const link = entry.manage_link
			const target = manageTarget(entry)
			if (!target) {
				failed[link] = true
				continue
			}
			if (stopped) {
				failed[link] = true
				continue
			}
			try {
				const status = await fetchStatus(target.id, decode(target.token))
				// Show each row as its answer arrives, not only once every row has.
				statuses[link] = status
				// A secret the server already expired has nothing left to manage.
				if (status.state === 'expired') expired.push(link)
			} catch (err) {
				failed[link] = true
				if (err instanceof RateLimited) stopped = true
			}
		}
		busy = false
		if (expired.length > 0) {
			for (const link of expired) forget(link)
			entries = listRecent()
		}
	}

	/** announce clears the live region and writes the new message once the DOM
	 * has seen it empty, so repeated removals announce again. */
	async function announce(text: string): Promise<void> {
		announcement = ''
		await tick()
		announcement = text
	}

	/** remove drops one row from this device; the secret itself is untouched.
	 * The key that was pressed goes with its row, so focus moves to the same key
	 * of the row that takes its place, or to the heading when none is left. */
	function remove(manageLink: string): void {
		const index = entries.findIndex((e) => e.manage_link === manageLink)
		const removed = entries.find((e) => e.manage_link === manageLink)
		forget(manageLink)
		entries = listRecent()
		if (removed) {
			undoEntries = [removed]
			undoKind = 'remove'
			void announce(t('recentRemoved'))
		}
		void focusAfterRemove(index)
	}

	/** focusAfterRemove keeps the next row's key visible above the undo bar.
	 * The bar is measured after it renders, then focus lands with that margin. */
	async function focusAfterRemove(index: number): Promise<void> {
		await tick()
		if (barEl) barHeight = barEl.getBoundingClientRect().height
		await tick()
		const keys = list?.querySelectorAll<HTMLElement>('.actions button')
		;(keys?.[Math.min(index, (keys?.length ?? 0) - 1)] ?? heading)?.focus()
	}

	/** clearAll empties the list in one go. Storage is cleared at once; only
	 * the rows themselves stay in this component so Undo can put them back. */
	function clearAll(): void {
		// From storage, not from the screen: another tab may have added a row, and
		// forgetAll drops that one too.
		const removed = listRecent()
		forgetAll()
		entries = []
		statuses = {}
		failed = {}
		if (removed.length > 0) {
			undoEntries = removed
			undoKind = 'clear'
			void announce(t('recentCleared'))
		}
		void focusAfterRender(() => heading)
	}

	/** undoLast merges the last removed rows back into storage and reloads their
	 * live status. The key disappears, so focus returns to the page heading. */
	async function undoLast(): Promise<void> {
		if (!undoEntries) return
		const restored = undoEntries
		undoEntries = null
		undoKind = null
		entries = restoreRecent(restored)
		void announce(t('recentRestored'))
		void loadStatuses()
		await focusAfterRender(() => heading)
	}

	/** stateText is the live state of one row, in the same words the manage page
	 * uses. While the status call is in flight the row says it is checking. */
	function stateText(entry: RecentEntry): string {
		const status = statuses[entry.manage_link]
		if (!status) {
			return failed[entry.manage_link] ? t('recentStatusFailed') : t('checking')
		}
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

	const fmt = (iso: string) => formatDateTime(new Date(iso))
</script>

<svelte:head>
	<meta name="robots" content="noindex" />
</svelte:head>

<section class="card flow appear" aria-labelledby="recent-title">
	<div>
		<h1 id="recent-title" tabindex="-1" bind:this={heading}>
			{t('recentTitle')}
		</h1>
		<p class="lead">{t('recentLead')}</p>
	</div>

	<p class="alert alert-warning alert-soft" role="note">
		<Icon name="shield" />{t('recentNote')}
	</p>

	{#if entries.length === 0}
		<div class="empty">
			<p class="hint">{t('recentEmpty')}</p>
			<a class="cta" href="/">{t('createTitle')}</a>
		</div>
	{:else}
		<ul
			class="list"
			class:with-undo={undoKind !== null}
			aria-busy={busy}
			bind:this={list}
			style:--undo-height={`${barHeight}px`}
		>
			{#each entries as entry, index (entry.manage_link)}
				<li class="row">
					<div class="facts">
						<span
							class="badge badge-soft"
							data-state={statuses[entry.manage_link]?.state ?? 'unknown'}
						>
							{stateText(entry)}
						</span>
						<p class="meta">
							<span>{t('created')}: {fmt(entry.created_at)}</span>
							<span>{t('expires')}: {fmt(entry.expires_at)}</span>
							<span>
								{t('viewsLabel')}:
								{entry.views === 1
									? t('readyOnce')
									: t('readyTimes', { n: entry.views })}
							</span>
						</p>
					</div>
					<div class="actions">
						<a
							class="cta"
							href={entry.manage_link}
							aria-label={t('recentManageRow', {
								n: index + 1,
								date: fmt(entry.created_at),
							})}
						>
							{t('recentManage')}
						</a>
						<ActionKey
							label={t('recentRemove')}
							ariaLabel={t('recentRemoveRow', {
								n: index + 1,
								date: fmt(entry.created_at),
							})}
							onrun={() => remove(entry.manage_link)}
						>
							{#snippet icon()}<Icon name="x" />{/snippet}
						</ActionKey>
					</div>
				</li>
			{/each}
		</ul>

		<hr class="rule" />
		<div class="clear">
			<ActionKey label={t('recentClearAll')} onrun={clearAll}>
				{#snippet icon()}<Icon name="trash" />{/snippet}
			</ActionKey>
		</div>
	{/if}

	{#if undoKind}
		<div class="undo-bar" bind:this={barEl} bind:clientHeight={barHeight}>
			<p class="hint">{notice}</p>
			<ActionKey label={t('undo')} onrun={undoLast}>
				{#snippet icon()}<Icon name="undo" />{/snippet}
			</ActionKey>
		</div>
	{/if}
	<p class="sr-only" role="status">{announcement}</p>
</section>

<style>
	/* A warning that is information, not an error: daisyUI paints it; the
	 * icon only has to sit on the same line as the sentence. */
	.alert {
		display: flex;
		align-items: flex-start;
		gap: 10px;
	}
	.alert :global(svg) {
		flex: none;
		margin-top: 2px;
	}
	.list {
		display: grid;
		gap: 0;
		list-style: none;
		margin: 0;
		padding: 0;
	}
	.row {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 12px 16px;
		flex-wrap: wrap;
		min-width: 0;
		padding: 16px 0;
		border-top: 1px solid var(--line);
	}
	.row:first-child {
		border-top: none;
	}
	/* While the bar is pinned to the bottom, a focused row must scroll clear of
	 * it rather than land behind it (WCAG 2.4.11). */
	.list.with-undo a.cta,
	.list.with-undo :global(button) {
		scroll-margin-bottom: calc(var(--undo-height, 0px) + 1rem);
	}
	.facts {
		display: grid;
		gap: 6px;
		min-width: 0;
		flex: 1 1 220px;
	}
	.badge {
		justify-self: start;
	}
	.meta {
		display: flex;
		flex-wrap: wrap;
		gap: 2px 12px;
		font-size: var(--text-caption);
		line-height: 1.45;
		color: var(--text-muted);
		font-variant-numeric: tabular-nums;
	}
	.actions {
		display: flex;
		align-items: center;
		gap: 12px;
		flex-wrap: wrap;
		min-width: 0;
	}
	.empty {
		display: grid;
		justify-items: start;
		gap: 10px;
	}
	.clear {
		display: flex;
		justify-content: flex-start;
	}
	/* It stays in view: the row removed can be far above the end of the list. */
	.undo-bar {
		position: sticky;
		bottom: 0;
		padding-block: 12px;
		background: var(--surface);
		border-top: 1px solid var(--line);
		display: flex;
		align-items: center;
		flex-wrap: wrap;
		gap: 12px;
		min-width: 0;
	}
	@media (max-width: 639px) {
		.actions {
			justify-content: space-between;
			width: 100%;
		}
	}
</style>
