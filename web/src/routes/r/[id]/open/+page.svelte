<script lang="ts">
	import { CopyButton, ScrambleText } from '@crstian/aurora-ui'
	import { onMount } from 'svelte'
	import { SvelteSet } from 'svelte/reactivity'
	import ActionKey from '#lib/ActionKey.svelte'
	import { copyFailedLabel, selectionHolds } from '#lib/clipboard.ts'
	import type { FileEntry } from '#lib/crypto/index.ts'
	import { decode, unmarshal } from '#lib/crypto/index.ts'
	import {
		canReveal,
		downloadDeadline,
		hasFileSystemAccess,
		IN_MEMORY_BUDGET,
		saveDecryptedDetailed,
	} from '#lib/downloads.ts'
	import { rateLimitMessage } from '#lib/errors.ts'
	import { formatBytes, sanitiseFileName } from '#lib/files.ts'
	import { focusAfterRender } from '#lib/focus.ts'
	import Icon from '#lib/Icon.svelte'
	import type { Key } from '#lib/i18n/en.ts'
	import { formatDateTime, t } from '#lib/i18n.svelte.ts'
	import { guardLeaving } from '#lib/leave-guard.ts'
	import {
		fetchResponseBlob,
		fetchResponseMeta,
		loadSuite2,
		type ResponseMeta,
		readResponse,
	} from '#lib/requests.ts'
	import {
		Backend,
		Network,
		NotFound,
		RateLimited,
		reloadOnFragmentChange,
		takeFragment,
	} from '#lib/sealbox.ts'
	import { setTitle } from '#lib/title.svelte.ts'
	import { page } from '$app/state'

	type Phase =
		| 'checking'
		| 'reopen'
		| 'ready'
		| 'retry'
		| 'revealing'
		| 'revealed'
		| 'gone'
		| 'broken'

	const id = page.params.id ?? ''

	let phase = $state<Phase>('checking')
	// The request master M stays in memory only and is the only way to
	// decrypt the answer (§4.2). Nothing is fetched before the reveal click,
	// so a link preview cannot burn the answer.
	let m: Uint8Array | null = null
	// The raw fragment, kept until the code that parses it has loaded.
	let fragment = ''
	let answer = $state('')
	let busy = $state(false)
	let error = $state('')
	// Files of the response (§4.3): manifest entries, the grants of the read,
	// the responder root and the request id, all kept in memory only.
	let meta = $state<ResponseMeta | null>(null)
	let revealedFiles = $state<FileEntry[]>([])
	let fileGrants = $state<Map<string, Uint8Array>>(new Map())
	// When the download window ends (spec §6.1) and what the page has said about it.
	let fileExpiresAt = $state<Date | null>(null)
	let deadlineNotice = $state('')
	let downloadNotice = $state('')
	let rootKey = $state<Uint8Array | null>(null)
	let requestIdBytes: Uint8Array | null = null
	// The element that holds the revealed answer, for the copy fallback below.
	let answerBox = $state<HTMLElement>()
	// The revealed card's heading: the reveal transition lands focus here so the
	// new screen is announced (WCAG 2.4.3).
	let answerHeading = $state<HTMLHeadingElement>()

	// Refuse before spending the single view (§3.6, §4.3): above the in-memory
	// budget and without the File System Access API, read is never called.
	let tooLarge = $derived(
		meta !== null &&
			!canReveal(
				meta.filesPaddedTotal,
				IN_MEMORY_BUDGET,
				hasFileSystemAccess(),
			),
	)

	// What the reader already took with them. Once the answer is on
	// screen, this page is the only copy until all of it is taken.
	let copied = $state(false)
	const savedFiles = new SvelteSet<string>()
	guardLeaving(
		() =>
			phase === 'revealed' &&
			((answer !== '' && !copied) ||
				revealedFiles.some((f) => !savedFiles.has(f.id))),
	)

	onMount(() => {
		// Opening the same link again in this tab only changes the fragment:
		// start over so it is read again.
		const stop = reloadOnFragmentChange()
		readLink()
		return stop
	})

	// The document title follows the phase (WCAG 2.4.2), in the current language.
	// oxlint-disable-next-line no-restricted-globals -- the document title follows the page state and the language; the layout renders it into <title>.
	$effect(() => {
		setTitle(
			phase === 'revealed'
				? t('answerTitle')
				: phase === 'gone'
					? t('openGoneTitle')
					: phase === 'broken'
						? t('brokenTitle')
						: phase === 'reopen'
							? t('reopenTitle')
							: t('openTitle'),
		)
	})

	// One polite warning a minute before the download window closes; never a
	// second-by-second countdown (WCAG 2.2.1). It only runs while files are shown.
	// oxlint-disable-next-line no-restricted-globals -- a timer around a state-driven deadline is a side effect the DOM cannot express.
	$effect(() => {
		const deadline = fileExpiresAt
		if (phase !== 'revealed' || revealedFiles.length === 0 || !deadline) return
		const left = deadline.getTime() - Date.now()
		if (left <= 0) return
		if (left <= 60_000) {
			deadlineNotice = t('filesDownloadEnding')
			return
		}
		const timer = setTimeout(() => {
			deadlineNotice = t('filesDownloadSoon')
		}, left - 60_000)
		return () => clearTimeout(timer)
	})

	/** readLink parses the fragment strictly (the URL then loses it, §3.2).
	 * On failure the private-link card explains that only the exact link
	 * kept at creation can open the answer. */
	async function readLink() {
		if (!fragment) fragment = takeFragment()
		if (!fragment) {
			// A reload: the key left the address bar with the first visit.
			phase = 'reopen'
			return
		}
		try {
			// Lazy import: the HPKE library stays out of the share pages.
			const s2 = await loadSuite2()
			m = s2.parsePrivateFragment(fragment)
			phase = 'ready'
		} catch (err) {
			if (!offerRetry(err)) phase = 'broken'
		}
	}

	/** offerRetry shows the retry card for a failure that is no verdict on the
	 * link (429, 5xx, no answer) and reports whether it did. */
	function offerRetry(err: unknown, noAnswer: Key = 'networkDown'): boolean {
		if (err instanceof RateLimited) error = rateLimitMessage(err.retryAfter)
		else if (err instanceof Backend) error = t('backendDown')
		else if (err instanceof Network) error = t(noAnswer)
		else return false
		phase = 'retry'
		return true
	}

	/** retry repeats the step that got no answer: loading the code that reads
	 * the link, or the reveal. False puts the aurora key in its failure state. */
	async function retry(): Promise<boolean> {
		if (m) return runReveal()
		error = ''
		await readLink()
		return error === ''
	}

	async function attemptReveal(keepCard = false) {
		if (busy || !m) return
		busy = true
		error = ''
		fileExpiresAt = null
		deadlineNotice = ''
		downloadNotice = ''
		// A retry keeps the retry card mounted so its key can show the outcome;
		// a check from the unavailable card keeps that card mounted too.
		if (!keepCard && phase !== 'retry') phase = 'revealing'
		// Until the read is sent, a lost answer cannot have spent the view.
		let noAnswer: Key = 'networkDown'
		try {
			const s2 = await loadSuite2()
			const requestId = decode(id)
			const keys = await s2.deriveKeys(m, requestId)
			// The metadata never burns: it tells the declared padded sizes
			// so an unsupported browser refuses before the read (§3.6).
			meta = await fetchResponseMeta(id, keys.readToken)
			if (
				!canReveal(
					meta.filesPaddedTotal,
					IN_MEMORY_BUDGET,
					hasFileSystemAccess(),
				)
			) {
				// Never spend the view we cannot use (§3.6). Compute the verdict
				// from the metadata just read instead of the derived flag, so
				// the decision never depends on a render.
				phase = 'ready'
				return
			}
			noAnswer = 'readLost'
			const read = await readResponse(id, keys.readToken)
			const opened = await s2.openWithRoot(m, requestId, read.envelope)
			const payload = unmarshal(opened.payload)
			answer = payload.text ?? ''
			revealedFiles = payload.files ?? []
			fileGrants = new Map(read.fileGrants.map((g) => [g.fileId, g.token]))
			fileExpiresAt =
				read.fileExpiresAt ??
				downloadDeadline(new Date(), meta?.expiresAt ?? null)
			rootKey = opened.root
			requestIdBytes = requestId
			phase = 'revealed'
			void focusAfterRender(() => answerHeading)
		} catch (err) {
			if (offerRetry(err, noAnswer)) return
			// Unknown id, not answered yet, already opened or expired all look
			// the same (§5). Anything else is open() failing on a tampered or
			// wrong-key input, without releasing plaintext (§4.3): only the
			// exact link can decrypt.
			phase = err instanceof NotFound ? 'gone' : 'broken'
		} finally {
			busy = false
		}
	}

	// downloadOne streams one response file through the suite 2 decryptor and
	// saves it, with the same sinks as the secret reveal page (§3.6).
	/** downloadOne writes one file; false shows the aurora key's failure label. */
	async function downloadOne(file: FileEntry): Promise<boolean> {
		const grant = fileGrants.get(file.id)
		const root = rootKey
		const rid = requestIdBytes
		if (!grant || !root || !rid) return false
		const s2 = await loadSuite2()
		const outcome = await saveDecryptedDetailed(
			sanitiseFileName(file.name),
			file.size,
			async () => {
				const blobStream = await fetchResponseBlob(id, file.id, grant)
				// Chunk j is released only after it verifies (§3.6).
				return s2.decryptRequestFile(
					root,
					rid,
					decode(file.id),
					file.size,
					blobStream,
				)
			},
		)
		if (outcome === 'saved') {
			savedFiles.add(file.id)
			downloadNotice = ''
			return true
		}
		if (outcome === 'expired') downloadNotice = t('answerFilesDownloadOver')
		return false
	}

	function reveal(e: SubmitEvent) {
		e.preventDefault()
		attemptReveal()
	}

	/** runReveal drives the aurora key: false shows its failure label. */
	async function runReveal(): Promise<boolean> {
		await attemptReveal()
		return error === ''
	}

	/** checkAgain tries the same private link from the unavailable card: an
	 * unanswered request may be answered later, and the view is still unspent. */
	async function checkAgain(): Promise<boolean> {
		await attemptReveal(true)
		return error === ''
	}

	/** oncopy runs after CopyButton wrote (or tried to) the clipboard. When
	 * the copy is refused, select the answer so the reader can copy it by hand.
	 * The scramble layer cannot be selected, so the selection is the real text
	 * whether it is drawn or not. */
	function onCopyAnswer(_value: string, ok: boolean) {
		if (ok) {
			copied = true
			return
		}
		const text = answerBox?.querySelector('.real') ?? answerBox
		if (text) window.getSelection()?.selectAllChildren(text)
	}

	/** onManualCopy counts the whole text copied by hand. */
	function onManualCopy() {
		if (phase === 'revealed' && selectionHolds(answer)) copied = true
	}
</script>

<svelte:document oncopy={onManualCopy} />
<svelte:head>
	<meta name="robots" content="noindex" />
</svelte:head>

{#if phase === 'checking'}
	<section class="card loading appear" aria-live="polite">
		<span class="spinner" aria-hidden="true"></span>{t('checking')}
	</section>
{:else if phase === 'ready' || phase === 'revealing'}
	<form
		class="card flow appear"
		onsubmit={reveal}
		aria-labelledby="open-title"
		novalidate
	>
		<div>
			<h1 id="open-title">{t('openTitle')}</h1>
			<p class="lead">{t('openLead')}</p>
			{#if meta && meta.filesCount > 0}
				<p class="hint">
					{t(meta.filesCount === 1 ? 'filesNoticeOne' : 'filesNotice', {
						n: meta.filesCount,
						size: formatBytes(meta.filesPaddedTotal),
					})}
				</p>
				{#if meta.expiresAt}
					<p class="hint">
						{t('filesDownloadBefore', { when: formatDateTime(meta.expiresAt) })}
					</p>
				{/if}
			{:else}
				<p class="hint">{t('answerFilesDownloadBefore')}</p>
			{/if}
		</div>
		{#if tooLarge}
			<p class="alert alert-error alert-soft" role="alert" id="too-large">
				<Icon name="alert" />{t('tooLargeNoFSA')}
			</p>
		{/if}
		{#if error}
			<p class="alert alert-error alert-soft" role="alert">
				<Icon name="alert" />{error}
			</p>
		{/if}
		<div class="key-wrap main-key" data-testid="open-submit">
			<ActionKey
				label={t('openButton')}
				savingLabel={t('revealing')}
				failedLabel={t('actionFailed')}
				retryLabel={t('tryAgain')}
				onrun={runReveal}
				variant="primary"
				disabled={tooLarge}
			>
				{#snippet icon()}<Icon name="eye" />{/snippet}
			</ActionKey>
		</div>
	</form>
{:else if phase === 'retry'}
	<section class="card flow appear" aria-labelledby="open-rl-title">
		<div>
			<h1 id="open-rl-title">{t('openTitle')}</h1>
			{#if meta && meta.filesCount > 0}
				<p class="hint">
					{t(meta.filesCount === 1 ? 'filesNoticeOne' : 'filesNotice', {
						n: meta.filesCount,
						size: formatBytes(meta.filesPaddedTotal),
					})}
				</p>
				{#if meta.expiresAt}
					<p class="hint">
						{t('filesDownloadBefore', { when: formatDateTime(meta.expiresAt) })}
					</p>
				{/if}
			{/if}
		</div>
		{#if error}
			<p class="alert alert-error alert-soft" role="alert">
				<Icon name="alert" />{error}
			</p>
		{/if}
		<ActionKey
			label={t('tryAgain')}
			savingLabel={t('checking')}
			failedLabel={t('actionFailed')}
			onrun={retry}
		>
			{#snippet icon()}<Icon name="refresh" />{/snippet}
		</ActionKey>
	</section>
{:else if phase === 'revealed'}
	<section class="card flow appear" aria-labelledby="answer-title">
		<h1 id="answer-title" tabindex="-1" bind:this={answerHeading}>
			{t('answerTitle')}
		</h1>
		{#if answer}
			<!-- svelte-ignore a11y_no_noninteractive_tabindex: a scrollable text region takes focus so it can scroll by keyboard -->
			<div
				class="answer-box mono"
				bind:this={answerBox}
				role="group"
				aria-label={t('answerBoxLabel')}
				tabindex="0"
			>
				<ScrambleText
					as="pre"
					text={answer}
					on={['mount', 'change']}
					charset="0123456789abcdefABCDEF~!@#$%^&*()+=_"
				/>
			</div>
			<CopyButton
				value={answer}
				showValue={false}
				label={t('copyAnswer')}
				copiedLabel={t('copied')}
				failedLabel={copyFailedLabel()}
				oncopy={onCopyAnswer}
			/>
		{/if}
		{#if revealedFiles.length > 0}
			<div>
				<h2 class="files-title">{t('filesRevealed')}</h2>
				{#if fileExpiresAt}
					<p class="hint" data-testid="files-deadline">
						{t('filesDownloadUntil', { when: formatDateTime(fileExpiresAt) })}
					</p>
				{/if}
				{#if deadlineNotice}
					<p class="hint" role="status">{deadlineNotice}</p>
				{/if}
				{#if downloadNotice}
					<p class="alert alert-error alert-soft" role="alert">
						<Icon name="alert" />{downloadNotice}
					</p>
				{/if}
				<ul class="filelist">
					{#each revealedFiles as file (file.id)}
						<li class="file">
							<span class="fname">{sanitiseFileName(file.name)}</span>
							<span class="fsize tabular">{formatBytes(file.size)}</span>
							<ActionKey
								label={t('download')}
								ariaLabel={t('downloadFile', {
									name: sanitiseFileName(file.name),
								})}
								savingLabel={t('downloading')}
								savedLabel={t('downloadDone')}
								failedLabel={t('actionFailed')}
								retryLabel={t('tryAgain')}
								onrun={() => downloadOne(file)}
							>
								{#snippet icon()}<Icon name="download" />{/snippet}
							</ActionKey>
						</li>
					{/each}
				</ul>
			</div>
		{/if}
		<!-- Its files stay on the server for a while, so this is only for text. -->
		{#if revealedFiles.length === 0}
			<p class="hint" role="status">{t('answerGone')}</p>
		{/if}
	</section>
{:else if phase === 'reopen'}
	<section class="card flow appear" aria-labelledby="reopen-title">
		<div>
			<h1 id="reopen-title">{t('reopenTitle')}</h1>
			<p class="lead">{t('reopenPrivateLead')}</p>
		</div>
	</section>
{:else if phase === 'gone'}
	<section class="card flow appear" aria-labelledby="open-gone-title">
		<div>
			<h1 id="open-gone-title">{t('openGoneTitle')}</h1>
			<p class="lead">{t('openGoneLead')}</p>
		</div>
		<div class="key-wrap" data-testid="open-check">
			<ActionKey
				label={t('checkAgain')}
				savingLabel={t('checking')}
				failedLabel={t('actionFailed')}
				retryLabel={t('tryAgain')}
				onrun={checkAgain}
			>
				{#snippet icon()}<Icon name="refresh" />{/snippet}
			</ActionKey>
		</div>
	</section>
{:else}
	<section class="card flow appear" aria-labelledby="broken-title">
		<div>
			<h1 id="broken-title">{t('brokenTitle')}</h1>
			<p class="lead">{t('brokenLead')}</p>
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
	/* The box the answer lives in: the scramble element sits inside it and draws
	 * the answer from the first frame, so nothing moves when its layer goes. The
	 * monospace face and size are this box's, inherited by the layer. Minimal on
	 * purpose: no border, no shadow, a faint brand tint on the card, and the text
	 * is the hero. The padding stays on this wrapper (the scramble layer aligns
	 * with the text through it), so the wave never drifts. Selection is the
	 * browser's own, over the real text: a drag or a double click takes the part
	 * under the pointer, and the scramble layer cannot be selected, so a copy
	 * never picks up a glyph. */
	.answer-box {
		position: relative;
		padding: 24px;
		border-radius: var(--radius);
		background: color-mix(in oklch, var(--brand) 7%, var(--surface));
		font-size: var(--text-lead);
		max-height: 50vh;
		overflow: auto;
	}
	/* Phones: 16px and less padding, matching the reveal page's box. */
	@media (max-width: 639px) {
		.answer-box {
			padding: 20px;
			font-size: var(--text-body);
		}
	}
	.files-title {
		font-size: var(--text-title);
		line-height: 1.3;
		font-weight: 600;
		margin-bottom: 10px;
	}
	.filelist {
		display: grid;
		grid-template-columns: minmax(0, 1fr);
		gap: 6px;
		margin: var(--space-2) 0 0;
		padding: 0;
		list-style: none;
	}
	.file {
		display: flex;
		align-items: center;
		flex-wrap: wrap;
		gap: 10px;
		padding: 8px 10px;
		border: 1px solid var(--line);
		border-radius: var(--radius-sm);
		background: var(--surface-sunken);
		font-size: var(--text-caption);
	}
	.fname {
		flex: 1;
		min-width: 0;
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}
	.fsize {
		color: var(--text-faint);
		font-size: var(--text-caption);
		flex: none;
	}
</style>
