<script lang="ts">
import { CopyButton } from '@crstian/aurora-ui'
import { onMount } from 'svelte'
import ActionKey from '#lib/ActionKey.svelte'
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
		return false
	}
}

let fragmentWasGiven = true
/** onKeyForm keeps Enter in the key field working: the aurora key is the
 * submit control, so the form only forwards. */
function onKeyForm(e: SubmitEvent) {
	e.preventDefault()
	submitKey()
}

function submitKey() {
	fragmentWasGiven = false
	keyError = false
	if (!parseKey(keyInput)) {
		keyError = true
		return
	}
	void useKey(keyInput)
}

/** onRevealForm keeps Enter in the password field working. */
function onRevealForm(e: SubmitEvent) {
	e.preventDefault()
	void reveal()
}

/** reveal decrypts the secret; false puts the aurora key in its failure state. */
async function reveal(): Promise<boolean> {
	if (!key || !meta) return false
	// Refuse before spending a view (spec §3.6): above the budget and no
	// File System Access API, read is never called.
	if (tooLarge) return false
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
		return true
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
		return false
	}
}

// downloadOne streams one file through decryptFile and saves it.
/** downloadOne writes one file; false shows the aurora key's failure label. */
async function downloadOne(file: FileEntry): Promise<boolean> {
	const grant = fileGrants.get(file.id)
	if (!grant || !srv || !rootKey) return false
	const name = sanitiseFileName(file.name)
	// Pick the sink from the decrypted size (spec §3.6): Blob in memory up
	// to the budget, File System Access API above it. The picker opens
	// first, while the click still counts as a user gesture.
	const sink = pickSink(file.size, IN_MEMORY_BUDGET, hasFileSystemAccess())
	let handle: FileSystemFileHandle | null = null
	if (sink === 'file-system') {
		handle = await pickSaveFile(name)
		if (!handle) return false
	} else if (sink === 'none') {
		return false
	}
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
			if (!(await writeToFile(handle, stream))) return false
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
		return true
	} catch {
		return false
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
	<form class="card flow appear" onsubmit={onKeyForm} aria-labelledby="key-title" novalidate>
		<div class="head">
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
		<div class="key-wrap" data-testid="key-submit">
			<ActionKey label={t('keyContinue')} onrun={submitKey} disabled={!keyInput.trim()} />
		</div>
	</form>
{:else if phase === 'ready' || phase === 'revealing'}
	<form class="card flow appear" onsubmit={onRevealForm} aria-labelledby="reveal-title">
		<div class="head">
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
		<div class="key-wrap" data-testid="reveal-submit">
			<ActionKey
				label={t('revealButton')}
				savingLabel={t('revealing')}
				failedLabel={t('revealButton')}
				retryLabel={t('tryAgain')}
				onrun={reveal}
				variant="primary"
				disabled={tooLarge || (meta?.hasPassword === true && !password)}
			/>
		</div>
	</form>
{:else if phase === 'revealed'}
	<section class="card flow appear" aria-labelledby="secret-title">
		<h1 id="secret-title">{t('secretRevealed')}</h1>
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
				<div class="code" role="group" aria-label={t('codeViewLabel')}>
					<pre class="gutter mono" aria-hidden="true">{lineNumbers.join('\n')}</pre>
					<pre id="secret-text" class="code-text mono">{secret}</pre>
				</div>
			{:else}
				<pre id="secret-text" class="secret mono unveil">{secret}</pre>
			{/if}
			<CopyButton value={secret} showValue={false} label={t('copySecret')} copiedLabel={t('copied')} oncopy={onCopySecret} />
		{/if}
		{#if revealedFiles.length > 0}
			<div>
				<h2 class="files-title">{t('filesRevealed')}</h2>
				<ul class="filelist">
					{#each revealedFiles as file (file.id)}
						<li class="file">
							<span class="fname">{sanitiseFileName(file.name)}</span>
							<span class="fsize tabular">{formatBytes(file.size)}</span>
							<ActionKey
								label={t('downloadFile', { name: sanitiseFileName(file.name) })}
								savingLabel={t('downloading')}
								savedLabel={t('downloadDone')}
								failedLabel={t('downloadFailed')}
								retryLabel={t('tryAgain')}
								onrun={() => downloadOne(file)}
							/>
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
	.view-row {
		display: flex;
		justify-content: flex-end;
		margin-bottom: -6px;
	}
	.code-toggle {
		display: inline-flex;
		align-items: center;
		gap: 10px;
		min-height: 44px;
		font-size: 13px;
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
	 * long a line is. The gutter sticks to the left while the text moves. */
	.code {
		display: grid;
		grid-template-columns: auto auto;
		max-height: 50vh;
		overflow: auto;
		border: 1px solid var(--line);
		border-radius: var(--radius-sm);
		background: var(--surface-sunken);
	}
	.code pre {
		margin: 0;
		padding-top: 14px;
		padding-bottom: 14px;
	}
	.gutter {
		position: sticky;
		left: 0;
		z-index: 1;
		padding-left: 14px;
		padding-right: 12px;
		text-align: right;
		color: var(--text-faint);
		border-right: 1px solid var(--line);
		background: var(--surface-sunken);
		user-select: none;
	}
	.code-text {
		padding-left: 14px;
		padding-right: 18px;
		white-space: pre;
		tab-size: 4;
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
</style>
