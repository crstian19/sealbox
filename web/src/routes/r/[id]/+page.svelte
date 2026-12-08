<script lang="ts">
import { ActionButton, ProgressButton } from '@crstian/aurora-ui'
import { onMount } from 'svelte'
import Attach from '#lib/Attach.svelte'
import { decode, marshal } from '#lib/crypto/index.ts'
import { type PickedFile, readFileBytes } from '#lib/files.ts'
import Icon from '#lib/Icon.svelte'
import { t } from '#lib/i18n.svelte.ts'
import { keyDisabled } from '#lib/keys.ts'
import {
	completeResponse,
	declareResponseFiles,
	fetchLimits,
	fetchRequestKey,
	MAX_TEXT_BYTES,
	sendResponse,
	uploadResponseFile,
} from '#lib/requests.ts'
import {
	type Limits,
	NotFound,
	RateLimited,
	takeFragment,
} from '#lib/sealbox.ts'
import { page } from '$app/state'

type Phase = 'checking' | 'ready' | 'ratelimited' | 'sent' | 'mismatch' | 'gone'

const id = page.params.id ?? ''

let phase = $state<Phase>('checking')
// Key material of the link, in memory only: the respond secret R and the
// token derived from it never appear in the URL again after the fragment
// is stripped (§4.2).
let r: Uint8Array | null = null
let hpk: Uint8Array | null = null
let pk: Uint8Array | null = null
let respondToken: Uint8Array | null = null
let text = $state('')
let busy = $state(false)
let error = $state('')
// Files attached to the response (§4.3): declared first, uploaded with the
// response upload token, then the envelope completes the response.
let pickedFiles = $state<PickedFile[]>([])
let limits = $state<Limits | null>(null)
let progress = $state('')

let bytes = $derived(new TextEncoder().encode(text).length)
let tooLong = $derived(bytes > MAX_TEXT_BYTES)
// Show what is left only near the limit, so the field stays quiet otherwise.
let nearLimit = $derived(bytes > MAX_TEXT_BYTES * 0.8)
const isMac =
	typeof navigator !== 'undefined' && /Mac|iPhone|iPad/.test(navigator.platform)
const shortcutKeys = isMac ? '⌘ Enter' : 'Ctrl Enter'

onMount(() => {
	// Opening the same link again in this tab only changes the fragment,
	// which does not reload the page: start over so it is read again.
	const restart = () => location.reload()
	window.addEventListener('hashchange', restart)
	void readLink()
	void loadLimits()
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
	try {
		// Lazy import: the HPKE library stays out of the share pages.
		const s2 = await import('#lib/crypto/suite2.ts')
		const fragment = takeFragment()
		try {
			const parsed = s2.parsePublicFragment(fragment)
			r = parsed.r
			hpk = parsed.hpk
		} catch {
			// A broken or missing link: the same state as the reveal page.
			phase = 'gone'
			return
		}
	} catch {
		phase = 'gone'
		return
	}
	await fetchKey()
}

/** fetchKey reads the published key and checks it against the link.
 * Safe to repeat after a rate limit: the parsed link stays in memory. */
async function fetchKey() {
	if (!r || !hpk) return
	phase = 'checking'
	error = ''
	pk = null
	respondToken = null
	try {
		const s2 = await import('#lib/crypto/suite2.ts')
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
		if (err instanceof RateLimited) {
			error = t('tooMany', { s: err.retryAfter })
			phase = 'ratelimited'
		} else {
			// Unknown id, expired, answered or a wrong link all look the
			// same (§5): the uniform not-found card.
			phase = 'gone'
		}
	}
}

/** streamToBlob drains an encrypted stream so fetch can send an exact
 * Content-Length, which the upload route requires (§4.3). */
async function streamToBlob(stream: ReadableStream<Uint8Array>): Promise<Blob> {
	const chunks: BlobPart[] = []
	const reader = stream.getReader()
	for (;;) {
		const { done, value } = await reader.read()
		if (done) break
		chunks.push(value as BlobPart)
	}
	return new Blob(chunks)
}

/** sendAnswer runs the whole response for the ProgressButton: it reports
 * the upload fraction the key fills with and reads the key's cancel signal. */
async function sendAnswer(
	report: (progress: number) => void = () => {},
	signal?: AbortSignal,
): Promise<boolean> {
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
		return false
	busy = true
	error = ''
	progress = ''
	const total = files.length
	try {
		const s2 = await import('#lib/crypto/suite2.ts')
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
			report(0)
			for (const f of files) {
				if (signal?.aborted) throw new DOMException('aborted', 'AbortError')
				progress = t('uploadingFile', { name: f.file.name })
				const data = await readFileBytes(f.file)
				const stream = await s2.encryptRequestFile(
					sender.root,
					requestId,
					decode(f.fileId),
					f.file.size,
					data,
				)
				await uploadResponseFile(
					id,
					f.fileId,
					reservation.uploadToken,
					await streamToBlob(stream),
					signal,
				)
				done++
				report(total > 0 ? done / total : 1)
				progress = t('fileDone', {
					name: f.file.name,
					done: String(done),
					total: String(files.length),
				})
			}
			await completeResponse(id, reservation.uploadToken, envelope)
		}
		report(1)
		text = ''
		pickedFiles = []
		progress = ''
		phase = 'sent'
		return true
	} catch (err) {
		progress = ''
		if (err instanceof NotFound) {
			// Already answered, expired or the link broken: first write
			// wins (§4.3).
			phase = 'gone'
		} else if (err instanceof RateLimited) {
			error = t('tooMany', { s: err.retryAfter })
			phase = 'ratelimited'
		} else {
			error = t('respondFailed')
		}
		return false
	} finally {
		busy = false
	}
}

/** send keeps the form's Enter and the keyboard shortcut on the same flow
 * the key runs. */
function send(e: SubmitEvent) {
	e.preventDefault()
	if (!busy) void sendAnswer()
}

/** retry repeats the step that was rate limited: the key fetch or the send. */
async function retry() {
	if (pk && r && respondToken) {
		await sendAnswer()
	} else {
		await fetchKey()
	}
}

function onKeydown(e: KeyboardEvent) {
	if (e.key === 'Enter' && (e.metaKey || e.ctrlKey)) {
		e.preventDefault()
		;(e.currentTarget as HTMLElement).closest('form')?.requestSubmit()
	}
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
				onkeydown={onKeydown}
				required
			></textarea>
			{#if tooLong}
				<p id="respond-error" class="hint danger">{t('tooLong', { n: MAX_TEXT_BYTES })}</p>
			{:else if nearLimit}
				<p id="respond-left" class="hint tabular">{t('charsLeft', { n: MAX_TEXT_BYTES - bytes })}</p>
			{/if}
		</div>
		{#if limits}
			<Attach limits={limits} bind:files={pickedFiles} />
		{/if}
		{#if progress}<p class="hint" role="status">{progress}</p>{/if}
		{#if error}<p class="alert alert-error alert-soft" role="alert"><Icon name="alert" />{error}</p>{/if}
		<div
			class="key-row key-primary"
			use:keyDisabled={((!text.trim() && pickedFiles.length === 0) || tooLong) && !busy}
		>
			<ProgressButton
				label={t('respondButton')}
				meta=""
				doneLabel={t('sentTitle')}
				retryLabel={t('tryAgain')}
				cancelLabel={t('cancel')}
				run={sendAnswer}
			/>
		</div>
		<p class="shortcut" aria-hidden="true">{t('shortcut', { keys: shortcutKeys })}</p>
	</form>
{:else if phase === 'ratelimited'}
	<section class="card flow appear" aria-labelledby="respond-rl-title">
		<div>
			<h1 id="respond-rl-title">{t('respondTitle')}</h1>
		</div>
		{#if error}<p class="alert alert-error alert-soft" role="alert"><Icon name="alert" />{error}</p>{/if}
		<ActionButton label={t('tryAgain')} savingLabel={t('checking')} failedLabel={t('respondFailed')} onrun={retry} />
	</section>
{:else if phase === 'sent'}
	<section class="card flow appear" aria-labelledby="sent-title">
		<div>
			<h1 id="sent-title">{t('sentTitle')}</h1>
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
		<a class="link-action" href="/">{t('createTitle')}</a>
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
		margin-top: -10px;
		text-align: center;
		font-size: 12px;
		color: var(--text-faint);
	}
	@media (hover: none) {
		.shortcut {
			display: none;
		}
	}
</style>
