<script lang="ts">
	import { onMount } from 'svelte'
	import ActionKey from '#lib/ActionKey.svelte'
	import Attach from '#lib/Attach.svelte'
	import { brandingData } from '#lib/branding.svelte.ts'
	import { decode, marshal } from '#lib/crypto/index.ts'
	import { rateLimitMessage } from '#lib/errors.ts'
	import { type PickedFile, planFiles, readFileBytes } from '#lib/files.ts'
	import { focusAfterRender } from '#lib/focus.ts'
	import Icon from '#lib/Icon.svelte'
	import { t } from '#lib/i18n.svelte.ts'
	import { guardLeaving } from '#lib/leave-guard.ts'
	import {
		completeResponse,
		declareResponseFiles,
		fetchRequestKey,
		loadSuite2,
		sendResponse,
		uploadResponseFile,
	} from '#lib/requests.ts'
	import {
		Backend,
		DEFAULT_MAX_TEXT_BYTES,
		fetchLimits,
		type Limits,
		Network,
		NotFound,
		RateLimited,
		reloadOnFragmentChange,
		takeFragment,
	} from '#lib/sealbox.ts'
	import {
		approxChars,
		shortcutKeys,
		submitOnShortcut,
		textBytes,
	} from '#lib/text.ts'
	import { setTitle } from '#lib/title.svelte.ts'
	import { page } from '$app/state'

	type Phase =
		| 'checking'
		| 'reopen'
		| 'ready'
		| 'retry'
		| 'sent'
		| 'mismatch'
		| 'gone'

	const id = page.params.id ?? ''

	let phase = $state<Phase>('checking')
	// Key material of the link, in memory only: the respond secret R and the
	// token derived from it never appear in the URL again after the fragment
	// is stripped (§4.2).
	let r: Uint8Array | null = null
	let hpk: Uint8Array | null = null
	// The raw fragment, kept until the code that parses it has loaded.
	let fragment = ''
	let pk: Uint8Array | null = null
	let respondToken: Uint8Array | null = null
	let text = $state('')
	let busy = $state(false)
	let error = $state('')
	// Bumped when the draft changes after a failure: remounting the key brings it
	// back from its failed state to the idle label.
	let actionReset = $state(0)
	// The sent card's heading: the send transition lands focus here so the new
	// screen is announced (WCAG 2.4.3).
	let sentHeading = $state<HTMLHeadingElement>()
	// Files attached to the response (§4.3): declared first, uploaded with the
	// response upload token, then the envelope completes the response.
	let pickedFiles = $state<PickedFile[]>([])
	let limits = $state<Limits | null>(null)
	let progress = $state('')

	/** Claim is one claimed response with files (§4.3): what was sealed for it
	 * and how far it got. All of it stays in memory. */
	interface Claim {
		uploadToken: Uint8Array
		root: Uint8Array
		envelope: Uint8Array
		files: PickedFile[]
		/** File ids the server confirmed. */
		uploaded: Set<string>
	}
	// While a claim is held the draft cannot change: the envelope is sealed and
	// its key encrypts exactly one message (§3.5, §4.3).
	let claim = $state.raw<Claim | null>(null)
	// The last write that got no clear reply, so a 404 after it is explained by
	// what we may have done ourselves.
	let unsure = $state<'' | 'claim' | 'answer'>('')

	let bytes = $derived(textBytes(text))
	// The text limit is the server's max_text_bytes (§9); the default only shapes
	// the counter until /api/limits answers.
	let maxText = $derived(limits?.max_text_bytes ?? DEFAULT_MAX_TEXT_BYTES)
	let tooLong = $derived(bytes > maxText)
	// Show what is left only near the limit, so the field stays quiet otherwise.
	let nearLimit = $derived(bytes > maxText * 0.8)

	guardLeaving(() => text.trim() !== '' || pickedFiles.length > 0)

	onMount(() => {
		// Opening the same link again in this tab only changes the fragment:
		// start over so it is read again.
		const stop = reloadOnFragmentChange()
		void readLink()
		void loadLimits()
		return stop
	})

	// The document title follows the phase (WCAG 2.4.2), in the current language.
	// oxlint-disable-next-line no-restricted-globals -- the document title follows the page state and the language; the layout renders it into <title>.
	$effect(() => {
		setTitle(
			phase === 'sent'
				? t('sentTitle')
				: phase === 'mismatch'
					? t('keyMismatchTitle')
					: phase === 'gone'
						? t('respondGoneTitle')
						: phase === 'reopen'
							? t('reopenTitle')
							: t('respondTitle'),
		)
	})

	/** loadLimits fetches the §9 file limits. A failure only disables the
	 * attachments: the response can still be text. */
	async function loadLimits() {
		try {
			limits = await fetchLimits()
		} catch {
			limits = null
		}
	}

	/** readLink parses the fragment once (the URL then loses it, §3.2) and
	 * pulls the key. Parsing never touches the API, the fetch does. */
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
			const parsed = s2.parsePublicFragment(fragment)
			r = parsed.r
			hpk = parsed.hpk
		} catch (err) {
			// A broken link looks like an unknown request.
			if (!offerRetry(err)) phase = 'gone'
			return
		}
		await fetchKey()
	}

	/** offerRetry shows the retry card for a failure that is no verdict on the
	 * request (429, 5xx, no answer) and reports whether it did. */
	function offerRetry(err: unknown): boolean {
		if (err instanceof RateLimited) error = rateLimitMessage(err.retryAfter)
		else if (err instanceof Backend) error = t('backendDown')
		else if (err instanceof Network) error = t('networkDown')
		else return false
		phase = 'retry'
		return true
	}

	/** fetchKey reads the published key and checks it against the link.
	 * Safe to repeat after a failure: the parsed link stays in memory. */
	async function fetchKey() {
		if (!r || !hpk) return
		// A retry keeps the retry card mounted so the key can show its own
		// progress and failure state.
		if (phase !== 'retry') phase = 'checking'
		error = ''
		pk = null
		respondToken = null
		try {
			const s2 = await loadSuite2()
			respondToken = await s2.respondToken(r, decode(id))
			pk = await fetchRequestKey(id, respondToken)
			// The link carries H(pk): if it does not match the key the server
			// serves, never encrypt (§4.2).
			try {
				await s2.checkKey(pk, hpk)
			} catch {
				phase = 'mismatch'
				return
			}
			phase = 'ready'
		} catch (err) {
			// Unknown id, expired, answered or a wrong link all look the same
			// (§5): the uniform not-found card.
			if (!offerRetry(err)) phase = 'gone'
		}
	}

	/** seal builds the envelope of the draft under a fresh HPKE context. Every
	 * key of the response derives from that context (§4.3), so a new one is the
	 * only way to encrypt other content. */
	async function seal(files: PickedFile[]) {
		if (!pk || !r) throw new Error('no request key')
		const s2 = await loadSuite2()
		const requestId = decode(id)
		const sender = await s2.senderContext(pk, r, requestId)
		const manifest = files.map((f) => ({
			id: f.fileId,
			name: f.file.name,
			type: f.file.type,
			size: f.file.size,
		}))
		const envelope = await s2.sealWithSender(
			sender,
			requestId,
			marshal(
				files.length > 0
					? { kind: 'files', text, files: manifest }
					: { kind: 'text', text },
			),
		)
		return { root: sender.root, envelope }
	}

	/** claimResponse seals the draft and claims the request for it (§4.3). The
	 * file ids are fresh on every claim: a late upload of a lapsed claim must
	 * never touch a blob of this one. */
	async function claimResponse(token: Uint8Array): Promise<Claim> {
		pickedFiles = planFiles(pickedFiles.map((f) => f.file))
		const files = pickedFiles
		// A file that cannot be read any more has to fail here, while the draft
		// can still change.
		for (const f of files) await f.file.slice(0, 1).arrayBuffer()
		const sealed = await seal(files)
		const reservation = await declareResponseFiles(
			id,
			token,
			files.map((f) => ({ fileId: f.fileId, paddedSize: f.paddedSize })),
		)
		return { ...sealed, ...reservation, files, uploaded: new Set() }
	}

	/** finishClaim uploads what is missing and completes the response. A file
	 * sent again gets a fresh nonce and with it a fresh key (§4.3); the envelope
	 * is always the one sealed for this claim, byte for byte. */
	async function finishClaim(c: Claim): Promise<void> {
		const s2 = await loadSuite2()
		for (const f of c.files) {
			if (c.uploaded.has(f.fileId)) continue
			progress = t('uploadingFile', { name: f.file.name })
			let data: Uint8Array
			try {
				data = await readFileBytes(f.file)
			} catch (err) {
				// The file changed or went away on disk, so this claim can never
				// finish: let the draft change and wait for the claim to lapse.
				claim = null
				unsure = 'claim'
				throw err
			}
			// The upload route requires an exact Content-Length (§4.3): the
			// encrypted blob goes in one piece, as on the create page.
			const blob = new Blob([
				(await s2.encryptRequestFile(
					c.root,
					decode(id),
					decode(f.fileId),
					data,
				)) as BlobPart,
			])
			await uploadResponseFile(id, f.fileId, c.uploadToken, blob)
			c.uploaded.add(f.fileId)
			progress = t('fileDone', {
				name: f.file.name,
				done: String(c.uploaded.size),
				total: String(c.files.length),
			})
		}
		await lastWrite(() => completeResponse(id, c.uploadToken, c.envelope))
	}

	/** lastWrite runs the call that delivers the answer. Without a clear reply
	 * it may have arrived, and a later 404 must not be read as a refusal. */
	async function lastWrite(call: () => Promise<void>): Promise<void> {
		try {
			await call()
		} catch (err) {
			if (noReply(err)) unsure = 'answer'
			throw err
		}
	}

	const noReply = (err: unknown) =>
		err instanceof Network || err instanceof Backend

	/** sendFiles sends a response with files. A claim that is still held goes on
	 * where it stopped: the server takes no second one while it lives. */
	async function sendFiles(token: Uint8Array): Promise<void> {
		if (claim) {
			try {
				return await finishClaim(claim)
			} catch (err) {
				// The claim lapsed on the server: the request is open again,
				// unless the answer arrived, which the new claim will tell.
				if (!(err instanceof NotFound)) throw err
			}
		}
		claim = null
		try {
			claim = await claimResponse(token)
		} catch (err) {
			if (noReply(err) && unsure === '') unsure = 'claim'
			throw err
		}
		unsure = ''
		await finishClaim(claim)
	}

	async function attemptSend() {
		const hasFiles = pickedFiles.length > 0
		if (
			busy ||
			(!text.trim() && !hasFiles) ||
			tooLong ||
			!pk ||
			!r ||
			!respondToken
		)
			return
		busy = true
		error = ''
		progress = ''
		const token = respondToken
		try {
			if (hasFiles) {
				await sendFiles(token)
			} else {
				const { envelope } = await seal([])
				await lastWrite(() => sendResponse(id, token, envelope))
			}
			text = ''
			pickedFiles = []
			claim = null
			phase = 'sent'
			void focusAfterRender(() => sentHeading)
		} catch (err) {
			// The form stays with the draft in it whatever happened: it is the
			// only copy.
			if (err instanceof NotFound) {
				// First write wins (§4.3), and the first may have been ours.
				error = t(
					unsure === 'answer'
						? 'respondMaybeSent'
						: unsure === 'claim'
							? 'respondHeld'
							: 'respondGoneLead',
				)
			} else if (err instanceof RateLimited) {
				error = rateLimitMessage(err.retryAfter)
			} else if (err instanceof Backend) {
				error = t('backendDown')
			} else if (err instanceof Network) {
				error = t('networkDown')
			} else {
				error = t('respondFailed')
			}
		} finally {
			progress = ''
			busy = false
		}
	}

	function send(e: SubmitEvent) {
		e.preventDefault()
		attemptSend()
	}

	/** clearFailure drops the old error and the key's failed state as soon as the
	 * person edits the draft, so the page never keeps contradicting the form. */
	function clearFailure() {
		if (error === '') return
		error = ''
		actionReset++
	}

	/** runSend drives the aurora key: false shows its failure label. */
	async function runSend(): Promise<boolean> {
		await attemptSend()
		return error === ''
	}

	/** retry repeats the load of the request that got no usable answer. False marks the failure so the aurora key shows its retry state. */
	async function retry(): Promise<boolean> {
		if (r) {
			await fetchKey()
		} else {
			error = ''
			await readLink()
		}
		return error === ''
	}
</script>

<svelte:head>
	<meta name="robots" content="noindex" />
</svelte:head>

{#if phase === 'checking'}
	<section class="card loading appear" aria-live="polite">
		<span class="spinner" aria-hidden="true"></span>{t('checking')}
	</section>
{:else if phase === 'ready'}
	<form
		class="card flow appear"
		onsubmit={send}
		aria-labelledby="respond-title"
		novalidate
	>
		<div>
			<h1 id="respond-title">{t('respondTitle')}</h1>
			<p class="lead">{t('respondLead', { name: brandingData.name })}</p>
		</div>
		<div>
			<label class="field-label" for="respond-text">{t('secretLabel')}</label>
			<textarea
				id="respond-text"
				class="textarea mono secret"
				bind:value={text}
				placeholder={t('secretPlaceholder')}
				rows="7"
				spellcheck="false"
				autocomplete="off"
				readonly={busy || claim !== null}
				aria-invalid={tooLong}
				aria-describedby={
					tooLong ? 'respond-error' : nearLimit ? 'respond-left' : undefined
				}
				onkeydown={submitOnShortcut}
				oninput={clearFailure}
				required
			></textarea>
			{#if tooLong}
				<p id="respond-error" class="hint danger">
					{t('tooLong', { n: Math.max(1, approxChars(text, bytes - maxText)) })}
				</p>
			{:else if nearLimit}
				<p id="respond-left" class="hint tabular">
					{t('charsLeft', { n: approxChars(text, maxText - bytes) })}
				</p>
			{/if}
		</div>
		{#if limits}
			<Attach
				{limits}
				bind:files={pickedFiles}
				locked={busy || claim !== null}
				onedit={clearFailure}
			/>
		{/if}
		{#if progress}<p class="hint" role="status">{progress}</p>{/if}
		{#if error}
			<p class="alert alert-error alert-soft" role="alert">
				<Icon name="alert" />{error}
			</p>
		{/if}
		{#if claim && !busy}<p class="hint">{t('respondLocked')}</p>{/if}
		<div class="key-wrap main-key" data-testid="send-submit">
			{#key actionReset}
				<ActionKey
					label={t('respondButton')}
					savingLabel={t('creating')}
					failedLabel={t('actionFailed')}
					retryLabel={t('tryAgain')}
					onrun={runSend}
					variant="primary"
					disabled={(!text.trim() && pickedFiles.length === 0) || tooLong}
					ariaDescribedBy="respond-shortcut"
				/>
			{/key}
		</div>
		<p class="shortcut" id="respond-shortcut">
			{t('shortcut', { keys: shortcutKeys() })}
		</p>
	</form>
{:else if phase === 'retry'}
	<section class="card flow appear" aria-labelledby="respond-rl-title">
		<div>
			<h1 id="respond-rl-title">{t('respondTitle')}</h1>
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
{:else if phase === 'sent'}
	<section class="card flow appear" aria-labelledby="sent-title">
		<div>
			<h1 id="sent-title" tabindex="-1" bind:this={sentHeading}>
				{t('sentTitle')}
			</h1>
			<p class="lead">{t('sentLead')}</p>
		</div>
	</section>
{:else if phase === 'reopen'}
	<section class="card flow appear" aria-labelledby="reopen-title">
		<div>
			<h1 id="reopen-title">{t('reopenTitle')}</h1>
			<p class="lead">{t('reopenLead')}</p>
		</div>
	</section>
{:else if phase === 'mismatch'}
	<section class="card flow appear" aria-labelledby="mismatch-title">
		<div>
			<h1 id="mismatch-title">{t('keyMismatchTitle')}</h1>
			<p class="lead">{t('keyMismatchLead')}</p>
		</div>
	</section>
{:else}
	<section class="card flow appear" aria-labelledby="gone-title">
		<div>
			<h1 id="gone-title">{t('respondGoneTitle')}</h1>
			<p class="lead">{t('respondGoneLead')}</p>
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
	.secret {
		resize: vertical;
		min-height: 140px;
	}
	.shortcut {
		margin-top: calc(-1 * var(--space-2));
		text-align: center;
		font-size: var(--text-caption);
		line-height: 1.45;
		color: var(--text-faint);
	}
	@media (hover: none) {
		.shortcut {
			display: none;
		}
	}
</style>
