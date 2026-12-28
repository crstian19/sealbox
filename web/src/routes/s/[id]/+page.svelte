<script lang="ts">
	import { CopyButton, ScrambleText } from '@crstian/aurora-ui'
	import { onMount, tick } from 'svelte'
	import { SvelteSet } from 'svelte/reactivity'
	import ActionKey from '#lib/ActionKey.svelte'
	import { brandingData } from '#lib/branding.svelte.ts'
	import { copyFailedLabel, selectionHolds } from '#lib/clipboard.ts'
	import type { FileEntry } from '#lib/crypto/index.ts'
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
	import { formatDateTime, t } from '#lib/i18n.svelte.ts'
	import { guardLeaving } from '#lib/leave-guard.ts'
	import {
		Backend,
		downloadFile,
		fetchMeta,
		keyFromInput,
		type Meta,
		Network,
		NotFound,
		parseKey,
		RateLimited,
		readSecretFiles,
		reloadOnFragmentChange,
		takeFragment,
	} from '#lib/sealbox.ts'
	import { setTitle } from '#lib/title.svelte.ts'
	import { page } from '$app/state'

	type Phase =
		| 'checking'
		| 'needKey'
		| 'ready'
		| 'retry'
		| 'revealing'
		| 'revealed'
		| 'gone'

	const id = page.params.id ?? ''
	let phase = $state<Phase>('checking')
	let key: Uint8Array | null = null
	let meta = $state<Meta | null>(null)
	let keyInput = $state('')
	let keyError = $state<'' | 'invalid' | 'other'>('')
	let password = $state('')
	let passwordWrong = $state(false)
	let passwordField = $state<HTMLInputElement>()
	let error = $state('')
	let secret = $state('')
	let viewsLeft = $state(0)
	// Files revealed with the secret: manifest entries plus download grants.
	let revealedFiles = $state<FileEntry[]>([])
	let fileGrants = $state<Map<string, Uint8Array>>(new Map())
	// When the download window ends (spec §6.1) and what the page has said about it.
	let fileExpiresAt = $state<Date | null>(null)
	let deadlineNotice = $state('')
	let downloadNotice = $state('')
	let srv = $state<Uint8Array | null>(null)
	let rootKey = $state<Uint8Array | null>(null)
	// The headings of the states that replace the key form: focus lands on them
	// after each transition so the change is announced (WCAG 2.4.3, 4.1.3).
	let revealHeading = $state<HTMLHeadingElement>()
	let secretHeading = $state<HTMLHeadingElement>()
	let goneHeading = $state<HTMLHeadingElement>()
	// The key field: an invalid key keeps focus here, next to the error.
	let keyField = $state<HTMLInputElement>()
	// The elements that hold the revealed text, one per view, for the copy
	// fallback below.
	let secretBox = $state<HTMLElement>()
	let codeBox = $state<HTMLElement>()

	// Code view: the revealed text monospaced, with its whitespace kept and a
	// number per line. The text is only ever rendered as text (Svelte escapes it),
	// so nothing in it can turn into markup. The choice is remembered per browser.
	const CODE_VIEW_KEY = 'sealbox.codeview'

	/** loadCodeView reads the remembered choice; a blocked store is simply off. */
	function loadCodeView(): boolean {
		try {
			return localStorage.getItem(CODE_VIEW_KEY) === '1'
		} catch {
			return false
		}
	}

	let codeView = $state(loadCodeView())

	/** setCodeView stores the choice next to the state it drives. */
	function setCodeView(on: boolean): void {
		codeView = on
		try {
			localStorage.setItem(CODE_VIEW_KEY, on ? '1' : '0')
		} catch {
			// Not remembering the choice is fine; the view still switches.
		}
	}

	/** lineNumbers counts the lines of the revealed text, from 1. */
	const lineNumbers = $derived.by(() => {
		const count = secret === '' ? 0 : secret.split('\n').length
		return Array.from({ length: count }, (_, i) => i + 1)
	})

	// Whether this browser may reveal the files at all (spec §3.6): above the
	// in-memory budget and without the File System Access API, the client must
	// refuse before calling read, so no view is spent.
	const tooLarge = $derived(
		meta !== null &&
			!canReveal(
				meta.filesPaddedTotal,
				IN_MEMORY_BUDGET,
				hasFileSystemAccess(),
			),
	)

	// What the reader already took with them. Once a secret with no views left is on
	// screen, this page is the only copy until all of it is taken.
	let copied = $state(false)
	const savedFiles = new SvelteSet<string>()
	guardLeaving(
		() =>
			phase === 'revealed' &&
			viewsLeft === 0 &&
			((secret !== '' && !copied) ||
				revealedFiles.some((f) => !savedFiles.has(f.id))),
	)

	onMount(() => {
		// Opening the same link again in this tab only changes the fragment:
		// start over so it is read again.
		const stop = reloadOnFragmentChange()
		// Read the fragment once and drop it from the address bar (spec §3.2).
		const fragment = takeFragment()
		if (!fragment) {
			phase = 'needKey'
			return stop
		}
		useKey(fragment)
		return stop
	})

	// The document title follows the reveal state (WCAG 2.4.2), in the current
	// language: the key form and the ready card say what they are, the revealed
	// and gone cards name themselves.
	// oxlint-disable-next-line no-restricted-globals -- the document title follows the page state and the language; the layout renders it into <title>.
	$effect(() => {
		setTitle(
			phase === 'revealed'
				? t('secretRevealed')
				: phase === 'gone'
					? t('goneTitle')
					: t('revealTitle'),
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

	async function useKey(raw: string) {
		key = parseKey(raw)
		if (!key) {
			phase = fragmentWasGiven ? 'gone' : 'needKey'
			keyError = fragmentWasGiven ? '' : 'invalid'
			return
		}
		await loadMeta()
	}

	/** loadMeta fetches the metadata with the parsed key. A retryable failure
	 * (429, 5xx, no answer) lands on the retry card with the key kept in memory, so the
	 * reader can try again without retyping anything. */
	async function loadMeta(): Promise<boolean> {
		if (!key) return false
		// The retry card and the reveal form stay mounted, so their key can show
		// its own progress and failure state.
		const revealing = phase === 'revealing'
		if (phase !== 'retry' && !revealing) phase = 'checking'
		error = ''
		try {
			meta = await fetchMeta(id, key)
			phase = 'ready'
			if (!revealing) void focusAfterRender(() => revealHeading)
			return true
		} catch (err) {
			if (err instanceof RateLimited) {
				error = rateLimitMessage(err.retryAfter)
				phase = 'retry'
			} else if (err instanceof Backend) {
				// A temporary backend fault is not a verdict on the link
				//: offer the retry instead of the gone card.
				error = t('backendDown')
				phase = 'retry'
			} else if (err instanceof Network) {
				error = t('networkDown')
				phase = 'retry'
			} else {
				phase = 'gone'
				void focusAfterRender(() => goneHeading)
			}
			return false
		}
	}

	/** retryMeta repeats the metadata fetch from the retry card; the boolean
	 * outcome puts the aurora key in its failure state when the retry fails too. */
	function retryMeta(): Promise<boolean> {
		return loadMeta()
	}

	let fragmentWasGiven = true
	/** onKeyForm keeps Enter in the key field working: the aurora key is the
	 * submit control, so the form only forwards. */
	function onKeyForm(e: SubmitEvent) {
		e.preventDefault()
		submitKey()
	}

	/** submitKey checks the typed key: false puts the aurora key in its failure
	 * state and keeps focus on the invalid field (the error carries the reason). */
	async function submitKey(): Promise<boolean> {
		fragmentWasGiven = false
		keyError = ''
		// Clear the old alert for a frame, so a second invalid key is a real DOM
		// change and the live region announces it again (WCAG 4.1.3).
		await tick()
		const parsed = keyFromInput(keyInput, id)
		if ('error' in parsed) {
			keyError = parsed.error
			await focusAfterRender(() => keyField)
			return false
		}
		void useKey(parsed.key)
		return true
	}

	/** onRevealForm keeps Enter in the password field working. */
	function onRevealForm(e: SubmitEvent) {
		e.preventDefault()
		void reveal()
	}

	/** reveal decrypts the secret; false puts the aurora key in its failure state. */
	async function reveal(): Promise<boolean> {
		// One reveal at a time: the form stays mounted while the first read is
		// in flight, so a second Enter must not spend another view (or show the
		// gone card after a success). Only 'ready' may start a read.
		if (phase !== 'ready') return false
		if (!key || !meta) return false
		// Refuse before spending a view (spec §3.6): above the budget and no
		// File System Access API, read is never called.
		if (tooLarge) return false
		phase = 'revealing'
		passwordWrong = false
		error = ''
		fileExpiresAt = null
		deadlineNotice = ''
		downloadNotice = ''
		try {
			const r = await readSecretFiles(id, key, meta.desc, password)
			secret = r.text
			viewsLeft = r.viewsLeft
			revealedFiles = r.files
			fileGrants = new Map(r.fileGrants.map((g) => [g.fileId, g.token]))
			fileExpiresAt =
				r.fileExpiresAt ?? downloadDeadline(new Date(), meta?.expiresAt ?? null)
			srv = r.srv
			rootKey = r.root
			password = ''
			phase = 'revealed'
			void focusAfterRender(() => secretHeading)
			return true
		} catch (err) {
			if (err instanceof RateLimited) {
				error = rateLimitMessage(err.retryAfter)
				phase = 'ready'
			} else if (err instanceof Backend) {
				// A temporary backend fault spent nothing: keep the form
				// usable with a retryable error.
				error = t('backendDown')
				phase = 'ready'
			} else if (err instanceof Network) {
				// The read may have run without its answer reaching us. The key
				// and the password stay, so the next try can still succeed.
				error = t('readLost')
				phase = 'ready'
			} else if (err instanceof NotFound && meta.hasPassword) {
				// A wrong password and a secret that went away in the meantime
				// answer alike (§5), but the metadata opens with the key alone:
				// while it still answers, it was the password. Focus returns to
				// the field with its text selected so the next try is one step.
				if (await loadMeta()) {
					passwordWrong = true
					await focusAfterRender(() => passwordField)
					passwordField?.select()
				}
			} else {
				phase = 'gone'
				void focusAfterRender(() => goneHeading)
			}
			return false
		}
	}

	// downloadOne streams one file through decryptFile and saves it.
	/** downloadOne writes one file; false shows the aurora key's failure label. */
	async function downloadOne(file: FileEntry): Promise<boolean> {
		const grant = fileGrants.get(file.id)
		const root = rootKey
		const secret = srv
		if (!grant || !root || !secret) return false
		const outcome = await saveDecryptedDetailed(
			sanitiseFileName(file.name),
			file.size,
			() => downloadFile(id, file.id, grant, root, secret, file.size),
		)
		if (outcome === 'saved') {
			savedFiles.add(file.id)
			downloadNotice = ''
			return true
		}
		if (outcome === 'expired') downloadNotice = t('filesDownloadOver')
		return false
	}

	/** oncopy runs after CopyButton wrote (or tried to) the clipboard. When
	 * the copy is refused, select the revealed text so the reader can copy it by
	 * hand. The scramble layer cannot be selected, so the selection is the real
	 * text whether it is drawn or not. */
	function onCopySecret(_value: string, ok: boolean) {
		if (ok) {
			copied = true
			return
		}
		const box = codeView ? codeBox : secretBox
		const text = box?.querySelector('.real') ?? box
		if (text) window.getSelection()?.selectAllChildren(text)
	}

	/** onManualCopy counts the whole text copied by hand. */
	function onManualCopy() {
		if (phase === 'revealed' && selectionHolds(secret)) copied = true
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
{:else if phase === 'needKey'}
	<form
		class="card flow appear"
		onsubmit={onKeyForm}
		aria-labelledby="key-title"
		novalidate
	>
		<div class="head">
			<h1 id="key-title">{t('revealTitle')}</h1>
			<p class="lead">{t('keyNeeded')}</p>
		</div>
		<div>
			<label class="field-label" for="key">{t('keyLabel')}</label>
			<input
				id="key"
				class="input mono"
				bind:this={keyField}
				bind:value={keyInput}
				placeholder={t('keyPlaceholder')}
				autocomplete="off"
				spellcheck="false"
				aria-invalid={keyError !== ''}
				aria-describedby={keyError ? 'key-error' : undefined}
			/>
			{#if keyError}
				<p id="key-error" class="hint danger" role="alert">
					{keyError === 'other' ? t('keyOtherSecret') : t('keyInvalid')}
				</p>
			{/if}
		</div>
		<div class="key-wrap main-key" data-testid="key-submit">
			<ActionKey
				label={t('keyContinue')}
				failedLabel={t('actionFailed')}
				retryLabel={t('tryAgain')}
				onrun={submitKey}
				variant="primary"
				disabled={!keyInput.trim()}
			>
				{#snippet icon()}<Icon name="key" />{/snippet}
			</ActionKey>
		</div>
	</form>
{:else if phase === 'ready' || phase === 'revealing'}
	<form
		class="card flow appear"
		onsubmit={onRevealForm}
		aria-labelledby="reveal-title"
	>
		<div class="head">
			<h1 id="reveal-title" tabindex="-1" bind:this={revealHeading}>
				{t('revealTitle')}
			</h1>
			{#if meta}
				<p class="lead">
					{t('revealLead', {
						name: brandingData.name,
						views:
							meta.viewsLeft === 1
								? t('revealOnceLeft')
								: t('revealTimesLeft', { n: meta.viewsLeft }),
					})}
				</p>
				{#if meta.filesCount > 0}
					<p class="hint">
						{t(meta.filesCount === 1 ? 'filesNoticeOne' : 'filesNotice', {
							n: meta.filesCount,
							size: formatBytes(meta.filesPaddedTotal),
						})}
					</p>
					{#if meta.expiresAt}
						<p class="hint">
							{t('filesDownloadBefore', {
								when: formatDateTime(meta.expiresAt),
							})}
						</p>
					{/if}
				{/if}
			{/if}
		</div>
		{#if meta?.hasPassword}
			<div>
				<label class="field-label" for="pw">{t('passwordLabel')}</label>
				<input
					id="pw"
					class="input"
					type="password"
					bind:this={passwordField}
					bind:value={password}
					autocomplete="current-password"
					aria-invalid={passwordWrong}
					aria-describedby="pw-hint"
				/>
				<p
					id="pw-hint"
					class="hint"
					class:danger={passwordWrong}
					role={passwordWrong ? 'alert' : undefined}
				>
					{passwordWrong ? t('passwordWrong') : t('passwordNeeded')}
				</p>
			</div>
		{/if}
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
		<div class="key-wrap main-key" data-testid="reveal-submit">
			<ActionKey
				label={t('revealButton')}
				savingLabel={t('revealing')}
				failedLabel={t('actionFailed')}
				retryLabel={t('tryAgain')}
				onrun={reveal}
				variant="primary"
				disabled={tooLarge || (meta?.hasPassword === true && !password)}
			>
				{#snippet icon()}<Icon name="eye" />{/snippet}
			</ActionKey>
		</div>
	</form>
{:else if phase === 'retry'}
	<section class="card flow appear" aria-labelledby="meta-retry-title">
		<div class="head">
			<h1 id="meta-retry-title">{t('revealTitle')}</h1>
		</div>
		{#if error}
			<p class="alert alert-error alert-soft" role="alert">
				<Icon name="alert" />{error}
			</p>
		{/if}
		<div class="key-wrap">
			<ActionKey
				label={t('tryAgain')}
				savingLabel={t('checking')}
				onrun={retryMeta}
			>
				{#snippet icon()}<Icon name="refresh" />{/snippet}
			</ActionKey>
		</div>
	</section>
{:else if phase === 'revealed'}
	<section class="card flow appear" aria-labelledby="secret-title">
		<h1 id="secret-title" tabindex="-1" bind:this={secretHeading}>
			{t('secretRevealed')}
		</h1>
		{#if secret}
			<div class="view-row">
				<label class="code-toggle">
					<input
						class="toggle toggle-primary"
						type="checkbox"
						checked={codeView}
						onchange={(e) => setCodeView(e.currentTarget.checked)}
					/>
					<span>{t('codeView')}</span>
				</label>
			</div>
			{#if codeView}
				<!-- svelte-ignore a11y_no_noninteractive_tabindex: a scrollable text region takes focus so it can scroll by keyboard -->
				<div
					class="code"
					role="group"
					aria-label={t('codeViewLabel')}
					tabindex="0"
				>
					<pre class="gutter mono" aria-hidden="true">{
						lineNumbers.join('\n')
					}</pre>
					<div class="code-box" bind:this={codeBox}>
						<ScrambleText
							as="pre"
							text={secret}
							on={['mount', 'change']}
							charset="0123456789abcdefABCDEF~!@#$%^&*()+=_"
							nowrap
						/>
					</div>
				</div>
			{:else}
				<!-- svelte-ignore a11y_no_noninteractive_tabindex: a scrollable text region takes focus so it can scroll by keyboard -->
				<div
					class="secret-box mono"
					bind:this={secretBox}
					role="group"
					aria-label={t('secretBoxLabel')}
					tabindex="0"
				>
					<ScrambleText
						as="pre"
						text={secret}
						on={['mount', 'change']}
						charset="0123456789abcdefABCDEF~!@#$%^&*()+=_"
					/>
				</div>
			{/if}
			<CopyButton
				value={secret}
				showValue={false}
				label={t('copySecret')}
				copiedLabel={t('copied')}
				failedLabel={copyFailedLabel()}
				oncopy={onCopySecret}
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
		<p class="hint" role="status">
			{viewsLeft === 0
				? t('revealedGone')
				: viewsLeft === 1
					? t('revealedLeftOne')
					: t('revealedLeft', { n: viewsLeft })}
		</p>
	</section>
{:else}
	<section class="card flow appear" aria-labelledby="gone-title">
		<div>
			<h1 id="gone-title" tabindex="-1" bind:this={goneHeading}>
				{t('goneTitle')}
			</h1>
			<p class="lead">{t('goneLead')}</p>
		</div>
		<a class="cta" href="/">{t('createTitle')}</a>
	</section>
{/if}

<style>
	.loading {
		display: flex;
		align-items: center;
		gap: 10px;
		color: var(--text-muted);
	}
	.danger {
		color: var(--danger);
	}
	/* The box the revealed text lives in: the scramble element sits inside it and
	 * draws the text from the first frame, so nothing moves when its layer goes.
	 * The monospace face and size are this box's, inherited by the layer. Minimal
	 * on purpose: no border, no shadow, a faint brand tint on the card, and the
	 * text is the hero. The padding stays on this wrapper (the scramble layer
	 * aligns with the text through it), so the wave never drifts. Selection is
	 * the browser's own, over the real text: a drag or a double click takes the
	 * part under the pointer, and the scramble layer cannot be selected, so a
	 * copy never picks up a glyph. */
	.secret-box {
		position: relative;
		padding: 24px;
		border-radius: var(--radius);
		background: color-mix(in oklch, var(--brand) 7%, var(--surface));
		font-size: var(--text-lead);
		max-height: 50vh;
		overflow: auto;
	}
	.view-row {
		display: flex;
		justify-content: flex-end;
		margin-bottom: -6px;
	}
	.code-toggle {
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
	.code-toggle .toggle {
		flex: none;
	}
	/* daisyUI's checked track is base-100, invisible on the card: paint the on
	 * state with the brand, as the password switch on the create page does. */
	.code-toggle .toggle:checked {
		background-color: var(--brand);
		border-color: var(--brand);
		--input-color: var(--brand-contrast);
	}
	/* The code block scrolls inside itself: the page keeps its width however
	 * long a line is. The gutter sticks to the left while the text moves. Same
	 * minimal treatment as the plain view: one faint tint, no border, no divider. */
	.code {
		display: grid;
		/* The text takes the free width, so short lines stay next to their
		 * numbers. */
		grid-template-columns: max-content 1fr;
		max-height: 50vh;
		overflow: auto;
		border-radius: var(--radius);
		background: color-mix(in oklch, var(--brand) 7%, var(--surface));
		font-size: var(--text-lead);
		line-height: 1.6;
	}
	.gutter {
		position: sticky;
		left: 0;
		z-index: 1;
		margin: 0;
		padding: 20px 14px 20px 20px;
		/* Pinned, not inherited: the gutter carries the global .mono class, which
		 * would otherwise drop it to 14px and misalign the numbers. */
		font-size: var(--text-lead);
		line-height: 1.6;
		text-align: right;
		color: var(--text-faint);
		/* Opaque, the same tint as the block: text scrolls under it unseen. */
		background: color-mix(in oklch, var(--brand) 7%, var(--surface));
		user-select: none;
	}
	/* The code text and its scramble layer share this cell. The lines never wrap
	 * (the element is told so) and the block scrolls; the tab stops are the
	 * cell's, inherited by both the text and the layer. */
	.code-box {
		position: relative;
		padding: 20px 24px 20px 20px;
		line-height: 1.6;
		tab-size: 4;
	}
	/* Phones: 16px and less padding, as the plain view. */
	@media (max-width: 639px) {
		.secret-box {
			padding: 20px;
			font-size: var(--text-body);
		}
		.code {
			font-size: var(--text-body);
		}
		.gutter {
			padding: 16px 12px 16px 16px;
			font-size: var(--text-body);
		}
		.code-box {
			padding: 16px 20px 16px 16px;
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
