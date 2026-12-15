<script lang="ts">
import { onMount } from 'svelte'
import ActionKey from '#lib/ActionKey.svelte'
import Attach from '#lib/Attach.svelte'
import { decode, marshal } from '#lib/crypto/index.ts'
import { type PickedFile, readFileBytes } from '#lib/files.ts'
import { focusAfterRender } from '#lib/focus.ts'
import Icon from '#lib/Icon.svelte'
import { t } from '#lib/i18n.svelte.ts'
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
import { SHORTCUT_KEYS, submitOnShortcut, textBytes } from '#lib/text.ts'
import { setTitle } from '#lib/title.svelte.ts'
import { page } from '$app/state'

type Phase = 'checking' | 'ready' | 'retry' | 'sent' | 'mismatch' | 'gone'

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
// The sent card's heading: the send transition lands focus here so the new
// screen is announced (WCAG 2.4.3).
let sentHeading = $state<HTMLHeadingElement>()
// Files attached to the response (§4.3): declared first, uploaded with the
// response upload token, then the envelope completes the response.
let pickedFiles = $state<PickedFile[]>([])
let limits = $state<Limits | null>(null)
let progress = $state('')

let bytes = $derived(textBytes(text))
// The text limit is the server's max_text_bytes (§9); the default only shapes
// the counter until /api/limits answers.
let maxText = $derived(limits?.max_text_bytes ?? DEFAULT_MAX_TEXT_BYTES)
let tooLong = $derived(bytes > maxText)
// Show what is left only near the limit, so the field stays quiet otherwise.
let nearLimit = $derived(bytes > maxText * 0.8)

onMount(() => {
	// Opening the same link again in this tab only changes the fragment:
	// start over so it is read again.
	const stop = reloadOnFragmentChange()
	void readLink()
	void loadLimits()
	return stop
})

// The document title follows the phase (WCAG 2.4.2), in the current language.
// biome-ignore lint/style/noRestrictedGlobals: the document title follows the page state and the language; the layout renders it into <title>.
$effect(() => {
	setTitle(
		phase === 'sent'
			? t('sentTitle')
			: phase === 'mismatch'
				? t('keyMismatchTitle')
				: phase === 'gone'
					? t('goneTitle')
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
	try {
		// Lazy import: the HPKE library stays out of the share pages.
		const s2 = await loadSuite2()
		const parsed = s2.parsePublicFragment(fragment)
		r = parsed.r
		hpk = parsed.hpk
	} catch (err) {
		// A broken or missing link is the same state as the reveal page.
		if (!offerRetry(err)) phase = 'gone'
		return
	}
	await fetchKey()
}

/** offerRetry shows the retry card for a failure that is no verdict on the
 * request (429, 5xx, no answer) and reports whether it did. */
function offerRetry(err: unknown): boolean {
	if (err instanceof RateLimited) error = t('tooMany', { s: err.retryAfter })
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

async function attemptSend() {
	const files = pickedFiles
	const hasFiles = files.length > 0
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
	try {
		const s2 = await loadSuite2()
		const requestId = decode(id)
		// One HPKE context per response: the envelope and every file key
		// derive from the same root (§4.3).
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
				hasFiles
					? { kind: 'files', text, files: manifest }
					: { kind: 'text', text },
			),
		)
		if (!hasFiles) {
			await sendResponse(id, respondToken, envelope)
		} else {
			// Declare first, so this sender owns the response (§4.3).
			const reservation = await declareResponseFiles(
				id,
				respondToken,
				files.map((f) => ({
					fileId: f.fileId,
					paddedSize: f.paddedSize,
				})),
			)
			let done = 0
			for (const f of files) {
				progress = t('uploadingFile', { name: f.file.name })
				const data = await readFileBytes(f.file)
				// The upload route requires an exact Content-Length (§4.3): the
				// encrypted blob goes in one piece, as on the create page.
				const blob = new Blob([
					(await s2.encryptRequestFile(
						sender.root,
						requestId,
						decode(f.fileId),
						data,
					)) as BlobPart,
				])
				await uploadResponseFile(id, f.fileId, reservation.uploadToken, blob)
				done++
				progress = t('fileDone', {
					name: f.file.name,
					done: String(done),
					total: String(files.length),
				})
			}
			await completeResponse(id, reservation.uploadToken, envelope)
		}
		text = ''
		pickedFiles = []
		progress = ''
		phase = 'sent'
		void focusAfterRender(() => sentHeading)
	} catch (err) {
		progress = ''
		if (err instanceof NotFound) {
			// Already answered, expired or the link broken: first write
			// wins (§4.3).
			phase = 'gone'
		} else if (err instanceof RateLimited) {
			error = t('tooMany', { s: err.retryAfter })
			phase = 'retry'
		} else if (err instanceof Backend) {
			// A temporary backend fault: the response was not necessarily
			// sent; the retry card re-runs the send.
			error = t('backendDown')
			phase = 'retry'
		} else {
			error = t('respondFailed')
		}
	} finally {
		busy = false
	}
}

function send(e: SubmitEvent) {
	e.preventDefault()
	attemptSend()
}

/** runSend drives the aurora key: false shows its failure label. */
async function runSend(): Promise<boolean> {
	await attemptSend()
	return error === ''
}

/** retry repeats the step that was rate limited: the key fetch or the send.
 * False marks the failure so the aurora key shows its retry state. */
async function retry(): Promise<boolean> {
	if (pk && r && respondToken) {
		await attemptSend()
	} else if (r) {
		await fetchKey()
	} else {
		error = ''
		await readLink()
	}
	return error === ''
}
</script>

<svelte:head><meta name="robots" content="noindex" /></svelte:head>

{#if phase === 'checking'}
	<section class="card loading appear" aria-live="polite">
		<span class="spinner" aria-hidden="true"></span>{t('checking')}
	</section>
{:else if phase === 'ready'}
	<form class="card flow appear" onsubmit={send} aria-labelledby="respond-title" novalidate>
		<div>
			<h1 id="respond-title">{t('respondTitle')}</h1>
			<p class="lead">{t('respondLead')}</p>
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
				aria-invalid={tooLong}
				aria-describedby={tooLong ? 'respond-error' : nearLimit ? 'respond-left' : undefined}
				onkeydown={submitOnShortcut}
				required
			></textarea>
			{#if tooLong}
				<p id="respond-error" class="hint danger">{t('tooLong', { n: maxText })}</p>
			{:else if nearLimit}
				<p id="respond-left" class="hint tabular">{t('charsLeft', { n: maxText - bytes })}</p>
			{/if}
		</div>
		{#if limits}
			<Attach limits={limits} bind:files={pickedFiles} />
		{/if}
		{#if progress}<p class="hint" role="status">{progress}</p>{/if}
		{#if error}<p class="alert alert-error alert-soft" role="alert"><Icon name="alert" />{error}</p>{/if}
		<div class="key-wrap" data-testid="send-submit">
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
		</div>
		<p class="shortcut" id="respond-shortcut">
			{t('shortcut', { keys: SHORTCUT_KEYS })}
		</p>
	</form>
{:else if phase === 'retry'}
	<section class="card flow appear" aria-labelledby="respond-rl-title">
		<div>
			<h1 id="respond-rl-title">{t('respondTitle')}</h1>
		</div>
		{#if error}<p class="alert alert-error alert-soft" role="alert"><Icon name="alert" />{error}</p>{/if}
		<ActionKey
			label={t('tryAgain')}
			savingLabel={t('checking')}
			failedLabel={t('actionFailed')}
			onrun={retry}
		/>
	</section>
{:else if phase === 'sent'}
	<section class="card flow appear" aria-labelledby="sent-title">
		<div>
			<h1 id="sent-title" tabindex="-1" bind:this={sentHeading}>{t('sentTitle')}</h1>
			<p class="lead">{t('sentLead')}</p>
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
			<h1 id="gone-title">{t('goneTitle')}</h1>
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
