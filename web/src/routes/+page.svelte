<script lang="ts">
import {
	ConfirmSheet,
	PasswordField,
	SegmentedControl,
	Select,
} from '@crstian/aurora-ui'
import { onMount, tick } from 'svelte'
import ActionKey from '#lib/ActionKey.svelte'
import Attach from '#lib/Attach.svelte'
import { getMe } from '#lib/auth.svelte.ts'
import CopyField from '#lib/CopyField.svelte'
import { checkLimits, type PickedFile, readFileBytes } from '#lib/files.ts'
import Generator from '#lib/Generator.svelte'
import Icon from '#lib/Icon.svelte'
import { duration, t } from '#lib/i18n.svelte.ts'
import { mediaQuery } from '#lib/media.svelte.ts'
import QrShare from '#lib/QrShare.svelte'
import { entryFromCreated, forget, remember } from '#lib/recent.ts'
import SignIn from '#lib/SignIn.svelte'
import {
	burn,
	type Created,
	CreateRestricted,
	createSecret,
	type FileInput,
	type Limits,
	RateLimited,
	Unauthorized,
} from '#lib/sealbox.ts'
import { mailtoHref } from '#lib/share.ts'

// Auth state: the layout calls me() on mount and populates the exported
// state; authMode and the authenticated flag come from that shared state.
// $derived.by tracks the $state mutation inside getMe() when me() finishes.
let meState = $derived.by(() => getMe())
let authMode = $derived(meState?.authMode ?? '')

// Defaults and choices follow spec §9 (default 1 view, 24 h; max 100 views, 7 days).
const MAX_TEXT = 65536
const expiries = [3600, 4 * 3600, 24 * 3600, 3 * 86400, 7 * 86400]
const viewChoices = [1, 2, 3, 5, 10]
// Labels the two choice controls offer; duration() and t() stay reactive,
// so a language switch rewrites both in place.
const expiryOptions = $derived(expiries.map(duration))
const viewOptions = $derived(
	viewChoices.map((n) => (n === 1 ? t('once') : t('times', { n }))),
)
// Values the handlers read: seconds for the expiry Select (its choice is
// the index inside expiries) and the view count for the segmented row.

let text = $state('')
// The two choice controls keep only the index of their choice; the values
// (seconds, view count) derive from it, so the state stays in one place.
let expiryIndex = $state(2)
let viewsIndex = $state(0)
// Values the handlers read: seconds for the expiry Select (its choice is
// the index inside expiries) and the view count for the segmented row.
const expiry = $derived(expiries[expiryIndex] ?? 24 * 3600)
const views = $derived(viewChoices[viewsIndex] ?? 1)
// The views row: aurora's SegmentedControl measures its own pixels and its
// five options need ~420px, so the card shows it only when there is room for
// it and keeps the same choice on an aurora Select on a phone. Only one of
// the two is mounted, so the 'Can be opened' name is never duplicated.
const roomy = mediaQuery('(min-width: 640px)')
let usePassword = $state(false)
let password = $state('')
let busy = $state(false)
let error = $state('')
let created = $state<Created | null>(null)
let deleted = $state(false)
let deletedHeading = $state<HTMLHeadingElement>()
let burning = $state(false)
// Off by default: the manage link is only kept in this browser when the
// reader ticks the box on the created card.
let remembered = $state(false)
let files = $state<PickedFile[]>([])
let fileError = $state('')
let limits = $state<Limits | null>(null)
let uploadProgress = $state<{ done: number; total: number } | null>(null)
let cancelController = $state<AbortController | null>(null)
// True when a create attempt got a 401: the session expired while the user
// was drafting. The draft stays in memory; the card offers Sign in.
let sessionExpired = $state(false)

let bytes = $derived(new TextEncoder().encode(text).length)
let tooLong = $derived(bytes > MAX_TEXT)
// Show what is left only near the limit, so the field stays quiet otherwise.
let nearLimit = $derived(bytes > MAX_TEXT * 0.8)
const isMac =
	typeof navigator !== 'undefined' && /Mac|iPhone|iPad/.test(navigator.platform)
const shortcutKeys = isMac ? '⌘ Enter' : 'Ctrl Enter'

onMount(async () => {
	try {
		const res = await fetch('/api/limits', { cache: 'no-store' })
		if (res.ok) limits = (await res.json()) as Limits
	} catch {
		// Limits unavailable: the Attach component shows nothing until they load.
	}
})

/** setRemembered keeps (or drops) this secret's manage link in this browser.
 * The share link and the key never reach storage. */
function setRemembered(on: boolean) {
	if (!created) return
	remembered = on
	if (on) remember(entryFromCreated(created))
	else forget(created.manageLink)
}

// The email handover: a mailto: URL built from the link, so no server sends
// anything and the message is the reader's own.
let mailto = $derived(
	created
		? mailtoHref(
				{
					subject: t('emailSubject'),
					intro: t('emailIntro'),
					note: t('emailNote'),
				},
				created.link,
			)
		: '',
)

function onKeydown(e: KeyboardEvent) {
	if (e.key === 'Enter' && (e.metaKey || e.ctrlKey)) {
		e.preventDefault()
		;(e.currentTarget as HTMLElement).closest('form')?.requestSubmit()
	}
}

// Text stays optional when at least one file is attached.
let fileViolation = $derived(limits ? checkLimits(files, limits) : null)
let canSubmit = $derived(
	(text.trim().length > 0 || files.length > 0) &&
		!tooLong &&
		!busy &&
		fileViolation === null &&
		(!usePassword || password.length > 0),
)

/** onSubmit keeps the form's own Ctrl+Enter shortcut working: the aurora key
 * is the submit control, so this only forwards. */
function onSubmit(e: SubmitEvent) {
	e.preventDefault()
	void submit()
}

/** submit creates the secret; false puts the aurora key in its failure state. */
async function submit(): Promise<boolean> {
	if (!canSubmit || !limits) return false
	busy = true
	error = ''
	fileError = ''
	cancelController = new AbortController()
	uploadProgress = files.length > 0 ? { done: 0, total: files.length } : null
	sessionExpired = false
	try {
		// Read every file into memory first: the encryptor needs the exact
		// bytes to declare the padded size (spec §3.6).
		const inputs: FileInput[] = []
		for (const f of files) {
			inputs.push({
				fileId: f.fileId,
				name: f.file.name,
				type: f.file.type,
				size: f.file.size,
				paddedSize: f.paddedSize,
				data: await readFileBytes(f.file),
			})
		}
		created = await createSecret(
			text,
			views,
			expiry,
			usePassword ? password : '',
			{
				files: inputs,
				onProgress: (done, total) => {
					uploadProgress = { done, total }
				},
				signal: cancelController.signal,
			},
		)
		text = ''
		password = ''
		files = []
	} catch (err) {
		if (err instanceof Unauthorized) {
			// Session expired mid-draft: keep the text, offer Sign in.
			sessionExpired = true
			error = t('sessionExpired')
			return false
		}
		error =
			err instanceof CreateRestricted
				? t('createRestricted')
				: err instanceof RateLimited
					? t('tooMany', { s: err.retryAfter })
					: t('createFailed')
		return false
	} finally {
		busy = false
		uploadProgress = null
		cancelController = null
	}
	return true
}

function cancelUpload() {
	cancelController?.abort()
}

/** doBurn uses the same manage capability as the manage page. The hold
 * sheet is the only caller, so a click can never delete by accident. */
async function doBurn() {
	if (!created || burning) return
	burning = true
	error = ''
	try {
		await burn(created.id, created.manageToken)
		// A burned secret has no status worth remembering.
		forget(created.manageLink)
		remembered = false
		deleted = true
		await tick()
		deletedHeading?.focus()
	} catch (err) {
		error =
			err instanceof RateLimited
				? t('tooMany', { s: err.retryAfter })
				: t('deleteFailed')
	} finally {
		burning = false
	}
}

function reset() {
	created = null
	deleted = false
	error = ''
	remembered = false
	usePassword = false
	files = []
	fileError = ''
}

const fmtWhen = (d: Date) =>
	new Intl.DateTimeFormat(undefined, {
		dateStyle: 'medium',
		timeStyle: 'short',
	}).format(d)
</script>

{#if created && deleted}
	<section class="card flow appear" aria-labelledby="deleted-title">
		<div class="head">
			<span class="badge badge-soft">{t('stateBurned')}</span>
			<h1 id="deleted-title" class="deleted-title" tabindex="-1" bind:this={deletedHeading}>{t('deleted')}</h1>
			<p class="lead">{t('deletedLead')}</p>
		</div>
		<div class="key-wrap">
			<ActionKey label={t('newSecret')} onrun={reset} />
		</div>
	</section>
{:else if created}
	<section class="card flow appear" aria-labelledby="ready-title">
		<div class="head">
			<h1 id="ready-title">{t('readyTitle')}</h1>
			<p class="lead">
				{t('readyLead', {
					views: created.views === 1 ? t('readyOnce') : t('readyTimes', { n: created.views }),
					when: fmtWhen(created.expiresAt),
				})}
			</p>
		</div>

		<CopyField id="link" label={t('copyLink')} value={created.link} primary />

		<div class="share">
			<QrShare text={created.link} id="qr-link" />
			<a class="cta" href={mailto}><Icon name="mail" />{t('shareByEmail')}</a>
		</div>
		<p class="hint share-hint">{t('emailHint')}</p>

		<div class="manage">
			<CopyField id="manage" label={t('manageTitle')} value={created.manageLink} />
			<p class="hint">{t('manageLead')}</p>
			<label class="remember">
				<input
					class="checkbox"
					type="checkbox"
					checked={remembered}
					onchange={(e) => setRemembered(e.currentTarget.checked)}
				/>
				<span>{t('rememberLabel')}</span>
			</label>
			{#if remembered}<p class="hint">{t('rememberHint')}</p>{/if}
		</div>

		<details class="more">
			<summary><Icon name="key" />{t('splitTitle')}</summary>
			<div class="flow inner">
				<p class="hint">{t('splitLead')}</p>
				<CopyField id="link-no-key" label={t('linkNoKey')} value={created.linkNoKey} />
				<CopyField id="key-only" label={t('keyOnly')} value={created.key} />
			</div>
		</details>

		{#if error}<p class="alert alert-error alert-soft" role="alert"><Icon name="alert" />{error}</p>{/if}

		<hr class="rule" />
		<div class="created-actions">
			<ActionKey label={t('newSecret')} onrun={reset} />
			<ConfirmSheet
				label={t('deleteNow')}
				title={t('deleteConfirm')}
				message=""
				holdLabel={t('holdToDelete')}
				holdHint={t('holdHint')}
				doneLabel={t('stateBurned')}
				cancelLabel={t('cancel')}
				onleave={doBurn}
				contained
			>
				{#snippet icon()}<Icon name="trash" />{/snippet}
			</ConfirmSheet>
		</div>
	</section>
{:else if authMode && !sessionExpired && !meState?.authenticated}
	<SignIn authMode={authMode} />
{:else}
	<form class="card flow appear" onsubmit={onSubmit} aria-labelledby="create-title" novalidate>
		<div class="head">
			<h1 id="create-title">{t('createTitle')}</h1>
			<p class="lead">{t('createLead')}</p>
		</div>

		<div class="body">
		<div class="secret-block">
			<div class="secret-head">
				<label class="field-label" for="secret">{t('secretLabel')}</label>
				<!-- The value generator sits by the field it fills: it draws
					the value in this page and writes it into the textarea. -->
				<Generator bind:value={text} />
			</div>
			<textarea
				id="secret"
				class="textarea mono secret"
				bind:value={text}
				placeholder={t('secretPlaceholder')}
				rows="7"
				spellcheck="false"
				autocomplete="off"
				aria-invalid={tooLong}
				aria-describedby={tooLong ? 'secret-error' : nearLimit ? 'secret-left' : undefined}
				onkeydown={onKeydown}
				required
			></textarea>
			{#if tooLong}
				<p id="secret-error" class="hint danger">{t('tooLong', { n: MAX_TEXT })}</p>
			{:else if nearLimit}
				<p id="secret-left" class="hint tabular">{t('charsLeft', { n: MAX_TEXT - bytes })}</p>
			{/if}
		</div>

		<div class="options-row">
		{#if limits}
			<Attach bind:files {limits} />
		{/if}

		<div class="options">
			<div>
				<span class="field-label">{t('expiresLabel')}</span>
				<Select
					label=""
					ariaLabel={t('expiresLabel')}
					options={expiryOptions}
					value={expiryOptions[expiryIndex]}
					onchange={(v) => (expiryIndex = Math.max(0, expiryOptions.indexOf(v)))}
				/>
			</div>
			<div>
				<span class="field-label">{t('viewsLabel')}</span>
				{#if roomy.current}
					<!-- aurora measures the tray in pixels. The wrapper keeps a resize
						from the wide layout to a narrow one from widening the page
						before the phone control mounts. -->
					<div class="wide">
						<SegmentedControl
							label={t('viewsLabel')}
							options={viewOptions}
							bind:selected={viewsIndex}
						/>
					</div>
				{:else}
					<Select
						label=""
						ariaLabel={t('viewsLabel')}
						options={viewOptions}
						value={viewOptions[viewsIndex] ?? ''}
						onchange={(v) => (viewsIndex = Math.max(0, viewOptions.indexOf(v)))}
					/>
				{/if}
			</div>
		</div>

		<div class="toggle-wrap">
			<label class="password-toggle">
				<input class="toggle toggle-primary toggle-lg" type="checkbox" bind:checked={usePassword} />
				<span>{t('passwordLabel')} <span class="opt">({t('passwordOptional')})</span></span>
			</label>
			{#if usePassword}
			<div class="pw">
				<PasswordField label={t('passwordLabel')} closedLabel={t('passwordLabel')} bind:value={password} autocomplete="new-password" strength={false} width={280} />
				<p class="hint">{t('passwordHint')}</p>
			</div>
			{/if}
		</div>

		{#if error}
			<p class="alert alert-error alert-soft" role="alert"><Icon name="alert" />{error}</p>
		{/if}

		{#if uploadProgress}
			<div class="upload-progress" role="status" aria-live="polite">
				<progress value={uploadProgress.done} max={uploadProgress.total}></progress>
				<span class="progress-text">{t('uploadingFile', { name: files[uploadProgress.done]?.file.name ?? '' })}</span>
				<ActionKey label={t('cancel')} onrun={cancelUpload} />
			</div>
		{/if}
		{#if sessionExpired}
			<a class="cta" href="/auth/login?return_to=/">
				<Icon name="shield" />{t('signInButton')}
			</a>
		{:else}
			<div class="key-wrap" data-testid="create-submit">
				<ActionKey
					label={t('createButton')}
					savingLabel={t('creating')}
					failedLabel={t('createFailed')}
					onrun={submit}
					variant="primary"
					disabled={!canSubmit}
				/>
			</div>
			<p class="shortcut" aria-hidden="true">{t('shortcut', { keys: shortcutKeys })}</p>
		{/if}
		<a class="instead" href="/request">{t('requestInstead')}</a>
		</div>
		</div>
	</form>
{/if}

<style>
	/* The card's own rhythm: what the page says, then the form itself. */
	.head,
	.body {
		display: grid;
		gap: 24px;
		min-width: 0;
	}
	.options-row {
		display: grid;
		gap: 24px;
		min-width: 0;
	}
	.secret-block {
		min-width: 0;
	}
	.secret-head {
		display: flex;
		flex-wrap: wrap;
		align-items: flex-start;
		justify-content: space-between;
		gap: 8px 16px;
		margin-bottom: 6px;
	}
	.secret-head .field-label {
		margin-bottom: 0;
	}
	/* Beside the generator the label sits against its first row instead of the
	 * middle of the two. */
	@media (min-width: 640px) {
		.secret-head .field-label {
			margin-top: 14px;
		}
	}
	.secret {
		resize: vertical;
		min-height: 140px;
	}
	.wide {
		max-width: 100%;
		overflow-x: auto;
		scrollbar-width: none;
	}
	.wide::-webkit-scrollbar {
		display: none;
	}
	.deleted-title {
		margin-top: 10px;
	}
	.danger {
		color: var(--danger);
	}
	.options {
		display: grid;
		grid-template-columns: minmax(0, 1fr);
		gap: 16px;
	}
	.password-toggle {
		display: inline-flex;
		align-items: center;
		gap: 12px;
		min-height: 44px;
		font-size: 14px;
		font-weight: 500;
		cursor: pointer;
	}
	.password-toggle .toggle {
		flex: none;
	}
	/* daisyUI's checked track is base-100, which on a white card is
	 * invisible: paint the on state with the brand instead. */
	.password-toggle .toggle:checked {
		background-color: var(--brand);
		border-color: var(--brand);
		--input-color: var(--brand-contrast);
	}
	@media (min-width: 900px) {
		.options {
			grid-template-columns: 160px minmax(0, 1fr);
		}
	}
	.opt {
		font-weight: 400;
		color: var(--text-faint);
	}
	.pw {
		margin-top: 12px;
	}
	.more {
		border-top: 1px solid var(--line);
		margin: 0 calc(-1 * clamp(20px, 4vw, 32px));
		padding: 0 clamp(20px, 4vw, 32px);
	}
	.manage .hint {
		margin-top: 8px;
	}
	/* The two ways to hand the link to someone else: the code for a phone, the
	 * mailto for the person's inbox. */
	.share {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 12px 16px;
		flex-wrap: wrap;
		min-width: 0;
	}
	.share-hint {
		margin-top: -14px;
	}
	.remember {
		display: inline-flex;
		align-items: center;
		gap: 12px;
		min-height: 44px;
		margin-top: 6px;
		font-size: 14px;
		font-weight: 500;
		cursor: pointer;
	}
	.remember .checkbox {
		flex: none;
	}
	.remember .checkbox:checked {
		background-color: var(--brand);
		border-color: var(--brand);
		--input-color: var(--brand-contrast);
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
	.more summary {
		display: flex;
		align-items: center;
		gap: 10px;
		padding: 14px 0;
		font-size: 14px;
		font-weight: 500;
		cursor: pointer;
		list-style: none;
		color: var(--text);
	}
	.more summary::-webkit-details-marker {
		display: none;
	}
	.more summary::after {
		content: '';
		margin-left: auto;
		width: 8px;
		height: 8px;
		border-right: 1.5px solid var(--text-faint);
		border-bottom: 1.5px solid var(--text-faint);
		transform: rotate(45deg);
		transition: transform 0.2s ease;
	}
	.more[open] summary::after {
		transform: rotate(-135deg);
	}
	.more .inner {
		padding: 0 0 16px;
		gap: 14px;
	}
	.more .hint {
		margin-top: 0;
	}
	.created-actions {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 12px;
		flex-wrap: wrap;
	}

	.upload-progress {
		display: grid;
		gap: 8px;
	}
	.upload-progress progress {
		width: 100%;
		height: 6px;
		border: none;
		border-radius: 999px;
		overflow: hidden;
		accent-color: var(--brand);
	}
	.progress-text {
		font-size: 13px;
		color: var(--text-muted);
	}
	.instead {
		display: block;
		margin-top: 10px;
		text-align: center;
		font-size: 13px;
		color: var(--text-faint);
		text-decoration: none;
	}
	@media (hover: hover) {
		.instead:hover {
			color: var(--text-muted);
		}
	}
</style>
