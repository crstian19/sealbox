<script lang="ts">
import { CopyButton } from '@crstian/aurora-ui'
import { onMount } from 'svelte'
import type { FileEntry } from '#lib/crypto/index.ts'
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
	downloadFile,
	fetchMeta,
	type Meta,
	NotFound,
	parseKey,
	RateLimited,
	readSecretFiles,
	takeFragment,
} from '#lib/sealbox.ts'
import { page } from '$app/state'

type Phase =
	| 'checking'
	| 'needKey'
	| 'ready'
	| 'revealing'
	| 'revealed'
	| 'gone'

const id = page.params.id ?? ''
let phase = $state<Phase>('checking')
let key: Uint8Array | null = null
let meta = $state<Meta | null>(null)
let keyInput = $state('')
let keyError = $state(false)
let password = $state('')
let passwordWrong = $state(false)
let error = $state('')
let secret = $state('')
let viewsLeft = $state(0)
// Files revealed with the secret: manifest entries plus download grants.
let revealedFiles = $state<FileEntry[]>([])
let fileGrants = $state<Map<string, Uint8Array>>(new Map())
let srv = $state<Uint8Array | null>(null)
let rootKey = $state<Uint8Array | null>(null)
// Per-file download state: 'idle' | 'downloading' | 'done' | 'error'.
let downloadState = $state<
	Map<string, 'idle' | 'downloading' | 'done' | 'error'>
>(new Map())

// Whether this browser may reveal the files at all (spec §3.6): above the
// in-memory budget and without the File System Access API, the client must
// refuse before calling read, so no view is spent.
const tooLarge = $derived(
	meta !== null &&
		!canReveal(meta.filesPaddedTotal, IN_MEMORY_BUDGET, hasFileSystemAccess()),
)

onMount(() => {
	// Opening the same link again in this tab only changes the fragment,
	// which does not reload the page: start over so it is read again.
	const restart = () => location.reload()
	window.addEventListener('hashchange', restart)
	// Read the fragment once and drop it from the address bar (spec §3.2).
	const fragment = takeFragment()
	if (!fragment) {
		phase = 'needKey'
		return
	}
	useKey(fragment)
})

async function useKey(raw: string) {
	key = parseKey(raw)
	if (!key) {
		phase = fragmentWasGiven ? 'gone' : 'needKey'
		keyError = !fragmentWasGiven
		return
	}
	phase = 'checking'
	try {
		meta = await fetchMeta(id, key)
		phase = 'ready'
	} catch (err) {
		if (err instanceof RateLimited) {
			error = t('tooMany', { s: err.retryAfter })
			phase = 'ready'
		} else {
			phase = 'gone'
		}
	}
}

let fragmentWasGiven = true
function submitKey(e: SubmitEvent) {
	e.preventDefault()
	fragmentWasGiven = false
	keyError = false
	if (!parseKey(keyInput)) {
		keyError = true
		return
	}
	useKey(keyInput)
}

async function reveal(e: SubmitEvent) {
	e.preventDefault()
	if (!key || !meta) return
	// Refuse before spending a view (spec §3.6): above the budget and no
	// File System Access API, read is never called.
	if (tooLarge) return
	phase = 'revealing'
	passwordWrong = false
	error = ''
	try {
		const r = await readSecretFiles(id, key, meta.desc, password)
		secret = r.text
		viewsLeft = r.viewsLeft
		revealedFiles = r.files
		fileGrants = new Map(r.fileGrants.map((g) => [g.fileId, g.token]))
		srv = r.srv
		rootKey = r.root
		password = ''
		phase = 'revealed'
	} catch (err) {
		if (err instanceof RateLimited) {
			error = t('tooMany', { s: err.retryAfter })
			phase = 'ready'
		} else if (err instanceof NotFound && meta.hasPassword) {
			// The metadata was there a moment ago, so a password secret
			// failing now most likely means a wrong password (it never
			// burns the secret unless the sender capped attempts).
			passwordWrong = true
			phase = 'ready'
		} else {
			phase = 'gone'
		}
	}
}

// downloadOne streams one file through decryptFile and saves it.
async function downloadOne(file: FileEntry) {
	const grant = fileGrants.get(file.id)
	if (!grant || !srv || !rootKey) return
	const name = sanitiseFileName(file.name)
	// Pick the sink from the decrypted size (spec §3.6): Blob in memory up
	// to the budget, File System Access API above it. The picker opens
	// first, while the click still counts as a user gesture.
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
		const stream = await downloadFile(
			id,
			file.id,
			grant,
			rootKey,
			srv,
			file.size,
		)
		if (handle) {
			if (!(await writeToFile(handle, stream))) {
				downloadState = new Map(downloadState).set(file.id, 'error')
				return
			}
		} else {
			const chunks: Uint8Array[] = []
			const reader = stream.getReader()
			for (;;) {
				const { done, value } = await reader.read()
				if (done) break
				chunks.push(value)
			}
			saveBlob(new Blob(chunks as BlobPart[]), name)
		}
		downloadState = new Map(downloadState).set(file.id, 'done')
	} catch {
		downloadState = new Map(downloadState).set(file.id, 'error')
	}
}

/** oncopy runs after CopyButton wrote (or tried to) the clipboard. When
 * the clipboard API is absent, select the pre so the user can copy by
 * hand, like the original fallback did. */
function onCopySecret() {
	const el = document.getElementById('secret-text')
	if (!navigator.clipboard && el) window.getSelection()?.selectAllChildren(el)
}

function formatBytes(n: number): string {
	if (n < 1024) return `${n} B`
	if (n < 1024 * 1024) return `${Math.round(n / 1024)} KiB`
	return `${Math.round(n / (1024 * 1024))} MiB`
}
</script>

<svelte:head><meta name="robots" content="noindex" /></svelte:head>

{#if phase === 'checking'}
	<section class="card loading appear" aria-live="polite">
		<span class="spinner" aria-hidden="true"></span>{t('checking')}
	</section>
{:else if phase === 'needKey'}
	<form class="card flow appear" onsubmit={submitKey} aria-labelledby="key-title" novalidate>
		<div>
			<h1 id="key-title">{t('revealTitle')}</h1>
			<p class="lead">{t('keyNeeded')}</p>
		</div>
		<div>
			<label class="field-label" for="key">{t('keyLabel')}</label>
			<input
				id="key"
				class="input mono"
				bind:value={keyInput}
				placeholder={t('keyPlaceholder')}
				autocomplete="off"
				spellcheck="false"
				aria-invalid={keyError}
				aria-describedby={keyError ? 'key-error' : undefined}
			/>
			{#if keyError}<p id="key-error" class="hint danger">{t('keyInvalid')}</p>{/if}
		</div>
		<button class="btn btn-primary btn-block" type="submit" disabled={!keyInput.trim()}><Icon name="key" />{t('keyContinue')}</button>
	</form>
{:else if phase === 'ready' || phase === 'revealing'}
	<form class="card flow appear" onsubmit={reveal} aria-labelledby="reveal-title">
		<div>
			<h1 id="reveal-title">{t('revealTitle')}</h1>
			{#if meta}
				<p class="lead">
					{t('revealLead', { views: meta.viewsLeft === 1 ? t('revealOnceLeft') : t('revealTimesLeft', { n: meta.viewsLeft }) })}
				</p>
			{/if}
		</div>
		{#if meta?.hasPassword}
			<div>
				<label class="field-label" for="pw">{t('passwordLabel')}</label>
				<input
					id="pw"
					class="input"
					type="password"
					bind:value={password}
					autocomplete="current-password"
					aria-invalid={passwordWrong}
					aria-describedby="pw-hint"
				/>
				<p id="pw-hint" class="hint" class:danger={passwordWrong}>{passwordWrong ? t('passwordWrong') : t('passwordNeeded')}</p>
			</div>
		{/if}
		{#if tooLarge}
			<p class="alert alert-error alert-soft" role="alert" id="too-large"><Icon name="alert" />{t('tooLargeNoFSA')}</p>
		{/if}
		{#if error}<p class="alert alert-error alert-soft" role="alert"><Icon name="alert" />{error}</p>{/if}
		<button
			class="btn btn-primary btn-block"
			type="submit"
			disabled={tooLarge || phase === 'revealing' || (meta?.hasPassword && !password)}
			aria-busy={phase === 'revealing'}
		>
			{#if phase === 'revealing'}<span class="spinner" aria-hidden="true"></span>{t('revealing')}{:else}<Icon name="eye" />{t('revealButton')}{/if}
		</button>
	</form>
{:else if phase === 'revealed'}
	<section class="card flow appear" aria-labelledby="secret-title">
		<h1 id="secret-title">{t('secretRevealed')}</h1>
		{#if secret}
			<pre id="secret-text" class="secret mono unveil">{secret}</pre>
			<CopyButton value={secret} showValue={false} label={t('copySecret')} copiedLabel={t('copied')} oncopy={onCopySecret} />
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
		<p class="hint" role="status">{viewsLeft === 0 ? t('revealedGone') : viewsLeft === 1 ? t('revealedLeftOne') : t('revealedLeft', { n: viewsLeft })}</p>
	</section>
{:else}
	<section class="card flow appear" aria-labelledby="gone-title">
		<div>
			<h1 id="gone-title">{t('goneTitle')}</h1>
			<p class="lead">{t('goneLead')}</p>
		</div>
		<a class="btn btn-primary" href="/">{t('createTitle')}</a>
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
	/* The secret wipes in from the left once, then is plain selectable text. */
	.unveil {
		animation: unveil 0.5s cubic-bezier(0.16, 1, 0.3, 1);
	}
	@keyframes unveil {
		from {
			clip-path: inset(0 100% 0 0);
			filter: blur(3px);
		}
	}
	.secret {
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
</style>
