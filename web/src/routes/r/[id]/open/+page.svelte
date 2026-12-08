<script lang="ts">
import { ActionButton, CopyButton } from '@crstian/aurora-ui'
import { onMount } from 'svelte'
import type { FileEntry } from '#lib/crypto/index.ts'
import { decode, unmarshal } from '#lib/crypto/index.ts'
import {
	canReveal,
	hasFileSystemAccess,
	IN_MEMORY_BUDGET,
	pickSaveFile,
	pickSink,
	saveBlob,
	writeToFile,
} from '#lib/downloads.ts'
import { sanitiseFileName } from '#lib/files.ts'
import Icon from '#lib/Icon.svelte'
import { t } from '#lib/i18n.svelte.ts'
import {
	fetchResponseBlob,
	fetchResponseMeta,
	type ResponseMeta,
	readResponse,
} from '#lib/requests.ts'
import { NotFound, RateLimited, takeFragment } from '#lib/sealbox.ts'
import { page } from '$app/state'

type Phase =
	| 'checking'
	| 'ready'
	| 'ratelimited'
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
let answer = $state('')
let busy = $state(false)
let error = $state('')
// Files of the response (§4.3): manifest entries, the grants of the read,
// the responder root and the request id, all kept in memory only.
let meta = $state<ResponseMeta | null>(null)
let revealedFiles = $state<FileEntry[]>([])
let fileGrants = $state<Map<string, Uint8Array>>(new Map())
let rootKey = $state<Uint8Array | null>(null)
let requestIdBytes: Uint8Array | null = null
let downloadState = $state<
	Map<string, 'idle' | 'downloading' | 'done' | 'error'>
>(new Map())

// Refuse before spending the single view (§3.6, §4.3): above the in-memory
// budget and without the File System Access API, read is never called.
let tooLarge = $derived(
	meta !== null &&
		!canReveal(meta.filesPaddedTotal, IN_MEMORY_BUDGET, hasFileSystemAccess()),
)

onMount(() => {
	// Opening the same link again in this tab only changes the fragment,
	// which does not reload the page: start over so it is read again.
	const restart = () => location.reload()
	window.addEventListener('hashchange', restart)
	readLink()
})

/** readLink parses the fragment strictly (the URL then loses it, §3.2).
 * On failure the private-link card explains that only the exact link
 * kept at creation can open the answer. */
async function readLink() {
	phase = 'checking'
	try {
		// Lazy import: the HPKE library stays out of the share pages.
		const s2 = await import('#lib/crypto/suite2.ts')
		const fragment = takeFragment()
		try {
			m = s2.parsePrivateFragment(fragment)
		} catch {
			phase = 'broken'
			return
		}
		phase = 'ready'
	} catch {
		phase = 'broken'
	}
}

async function attemptReveal() {
	if (busy || !m) return
	busy = true
	error = ''
	phase = 'revealing'
	try {
		const s2 = await import('#lib/crypto/suite2.ts')
		const requestId = decode(id)
		const keys = await s2.deriveKeys(m, requestId)
		try {
			// The metadata never burns: it tells the declared padded sizes
			// so an unsupported browser refuses before the read (§3.6).
			meta = await fetchResponseMeta(id, keys.readToken)
		} catch (err) {
			if (err instanceof RateLimited) {
				error = t('tooMany', { s: err.retryAfter })
				phase = 'ratelimited'
				return
			}
			// Unknown id, not answered yet, already opened or expired all
			// look the same (§5).
			if (err instanceof NotFound) {
				phase = 'gone'
				return
			}
			throw err
		}
		if (
			!canReveal(meta.filesPaddedTotal, IN_MEMORY_BUDGET, hasFileSystemAccess())
		) {
			// Never spend the view we cannot use (§3.6). Compute the verdict
			// from the metadata just read instead of the derived flag, so
			// the decision never depends on a render.
			phase = 'ready'
			return
		}
		let read: Awaited<ReturnType<typeof readResponse>>
		try {
			read = await readResponse(id, keys.readToken)
		} catch (err) {
			if (err instanceof RateLimited) {
				error = t('tooMany', { s: err.retryAfter })
				phase = 'ratelimited'
				return
			}
			if (err instanceof NotFound) {
				phase = 'gone'
				return
			}
			throw err
		}
		const opened = await s2.openWithRoot(m, requestId, read.envelope)
		const payload = unmarshal(opened.payload)
		answer = payload.text ?? ''
		revealedFiles = payload.files ?? []
		fileGrants = new Map(read.fileGrants.map((g) => [g.fileId, g.token]))
		rootKey = opened.root
		requestIdBytes = requestId
		phase = 'revealed'
	} catch {
		// open() fails on every tampered or wrong-key input without
		// releasing plaintext (§4.3): only the exact link can decrypt.
		phase = 'broken'
	} finally {
		busy = false
	}
}

// downloadOne streams one response file through the suite 2 decryptor and
// saves it, with the same sinks as the secret reveal page (§3.6).
async function downloadOne(file: FileEntry) {
	const grant = fileGrants.get(file.id)
	if (!grant || !rootKey || !requestIdBytes) return
	const s2 = await import('#lib/crypto/suite2.ts')
	const name = sanitiseFileName(file.name)
	const sink = pickSink(file.size, IN_MEMORY_BUDGET, hasFileSystemAccess())
	let handle: FileSystemFileHandle | null = null
	if (sink === 'file-system') {
		handle = await pickSaveFile(name)
		if (!handle) return
	} else if (sink === 'none') {
		downloadState = new Map(downloadState).set(file.id, 'error')
		return
	}
	downloadState = new Map(downloadState).set(file.id, 'downloading')
	try {
		// The blob fetch first, then the chunked decrypt: chunk j is
		// released only after it verifies (§3.6).
		const blobStream = await fetchResponseBlob(id, file.id, grant)
		const plain = await s2.decryptRequestFile(
			rootKey,
			requestIdBytes,
			decode(file.id),
			file.size,
			blobStream,
		)
		const stream = new ReadableStream<Uint8Array>({
			async start(controller) {
				try {
					for await (const chunk of plain) controller.enqueue(chunk)
					controller.close()
				} catch (e) {
					controller.error(e)
				}
			},
		})
		if (handle) {
			if (!(await writeToFile(handle, stream))) {
				downloadState = new Map(downloadState).set(file.id, 'error')
				return
			}
		} else {
			const chunks: BlobPart[] = []
			const reader = stream.getReader()
			for (;;) {
				const { done, value } = await reader.read()
				if (done) break
				chunks.push(value as BlobPart)
			}
			saveBlob(new Blob(chunks), name)
		}
		downloadState = new Map(downloadState).set(file.id, 'done')
	} catch {
		downloadState = new Map(downloadState).set(file.id, 'error')
	}
}

function formatBytes(n: number): string {
	if (n < 1024) return `${n} B`
	if (n < 1024 * 1024) return `${Math.round(n / 1024)} KiB`
	return `${Math.round(n / (1024 * 1024))} MiB`
}

async function reveal(e: SubmitEvent) {
	e.preventDefault()
	attemptReveal()
}

/** oncopy runs after CopyButton wrote (or tried to) the clipboard.
 * When the clipboard API is absent, select the answer so the user can
 * copy by hand, like the original fallback did. */
function onCopyAnswer() {
	const el = document.getElementById('answer-text')
	if (!navigator.clipboard && el) window.getSelection()?.selectAllChildren(el)
}
</script>

<svelte:head><meta name="robots" content="noindex" /></svelte:head>

{#if phase === 'checking'}
	<section class="card loading appear" aria-live="polite">
		<span class="spinner" aria-hidden="true"></span>{t('checking')}
	</section>
{:else if phase === 'ready' || phase === 'revealing'}
	<form class="card flow appear" onsubmit={reveal} aria-labelledby="open-title" novalidate>
		<div>
			<h1 id="open-title">{t('openTitle')}</h1>
			<p class="lead">{t('openLead')}</p>
		</div>
		{#if tooLarge}
			<p class="alert alert-error alert-soft" role="alert" id="too-large"><Icon name="alert" />{t('tooLargeNoFSA')}</p>
		{/if}
		{#if error}<p class="alert alert-error alert-soft" role="alert"><Icon name="alert" />{error}</p>{/if}
		<button class="btn btn-primary btn-block" type="submit" disabled={tooLarge || phase === 'revealing'} aria-busy={phase === 'revealing'}>
			{#if phase === 'revealing'}<span class="spinner" aria-hidden="true"></span>{t('revealing')}{:else}<Icon name="eye" />{t('openButton')}{/if}
		</button>
	</form>
{:else if phase === 'ratelimited'}
	<section class="card flow appear" aria-labelledby="open-rl-title">
		<div>
			<h1 id="open-rl-title">{t('openTitle')}</h1>
		</div>
		{#if error}<p class="alert alert-error alert-soft" role="alert"><Icon name="alert" />{error}</p>{/if}
		<ActionButton label={t('tryAgain')} savingLabel={t('checking')} failedLabel={t('respondFailed')} onrun={attemptReveal} />
	</section>
{:else if phase === 'revealed'}
	<section class="card flow appear" aria-labelledby="answer-title">
		<h1 id="answer-title">{t('answerTitle')}</h1>
		{#if answer}
			<pre id="answer-text" class="answer mono unveil">{answer}</pre>
			<CopyButton value={answer} showValue={false} label={t('copyAnswer')} copiedLabel={t('copied')} oncopy={onCopyAnswer} />
		{/if}
		{#if revealedFiles.length > 0}
			<div>
				<h2 class="files-title">{t('filesRevealed')}</h2>
				<ul class="filelist">
					{#each revealedFiles as file (file.id)}
						{@const state = downloadState.get(file.id) ?? 'idle'}
						<li class="file">
							<span class="fname">{sanitiseFileName(file.name)}</span>
							<span class="fsize tabular">{formatBytes(file.size)}</span>
							<button
								class="btn btn-secondary btn-sm"
								type="button"
								disabled={state === 'downloading'}
								aria-label={t('downloadFile', { name: sanitiseFileName(file.name) })}
								onclick={() => downloadOne(file)}
							>
								{#if state === 'downloading'}
									<span class="spinner" aria-hidden="true"></span>{t('downloading')}
								{:else if state === 'done'}
									<Icon name="check" />{t('downloadDone')}
								{:else if state === 'error'}
									<Icon name="alert" />{t('downloadFailed')}
								{:else}
									<Icon name="link" />{t('downloadFile', { name: sanitiseFileName(file.name) })}
								{/if}
							</button>
						</li>
					{/each}
				</ul>
			</div>
		{/if}
	</section>
{:else if phase === 'gone'}
	<section class="card flow appear" aria-labelledby="open-gone-title">
		<div>
			<h1 id="open-gone-title">{t('openGoneTitle')}</h1>
			<p class="lead">{t('openGoneLead')}</p>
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
	/* The answer wipes in from the left once, then is plain selectable text. */
	.unveil {
		animation: unveil 0.5s cubic-bezier(0.16, 1, 0.3, 1);
	}
	@keyframes unveil {
		from {
			clip-path: inset(0 100% 0 0);
			filter: blur(3px);
		}
	}
	.files-title {
		font-size: 16px;
		font-weight: 600;
		margin-bottom: 10px;
	}
	.filelist {
		display: grid;
		gap: 6px;
		margin: 0;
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
		font-size: 14px;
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
		font-size: 13px;
		flex: none;
	}
	.btn-sm {
		min-height: 44px;
		padding: 0 12px;
		font-size: 13px;
	}
	@media (max-width: 480px) {
		.file .btn {
			width: 100%;
		}
	}
	.answer {
		margin: 0;
		padding: 16px;
		border: 1px solid var(--line);
		border-radius: var(--radius-sm);
		background: var(--surface-sunken);
		white-space: pre-wrap;
		overflow-wrap: anywhere;
		max-height: 50vh;
		overflow: auto;
		user-select: all;
	}
</style>
