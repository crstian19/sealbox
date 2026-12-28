<script lang="ts">
	import {
		ConfirmSheet,
		PasswordField,
		SegmentedControl,
		Select,
	} from '@crstian/aurora-ui'
	import { onMount, tick } from 'svelte'
	import { MediaQuery } from 'svelte/reactivity'
	import ActionKey from '#lib/ActionKey.svelte'
	import Attach from '#lib/Attach.svelte'
	import { getMe } from '#lib/auth.svelte.ts'
	import { brandingData } from '#lib/branding.svelte.ts'
	import CopyField from '#lib/CopyField.svelte'
	import { deleteFailure, failure } from '#lib/errors.ts'
	import { checkLimits, type PickedFile } from '#lib/files.ts'
	import { focusAfterRender } from '#lib/focus.ts'
	import Generator from '#lib/Generator.svelte'
	import Icon from '#lib/Icon.svelte'
	import Intro from '#lib/Intro.svelte'
	import { duration, formatDateTime, t } from '#lib/i18n.svelte.ts'
	import { confirmLeave, guardLeaving } from '#lib/leave-guard.ts'
	import QrShare from '#lib/QrShare.svelte'
	import { entryFromCreated, forget, remember } from '#lib/recent.ts'
	import SignIn from '#lib/SignIn.svelte'
	import {
		burn,
		type Created,
		createSecret,
		DEFAULT_MAX_TEXT_BYTES,
		type FileInput,
		fetchLimits,
		type Limits,
	} from '#lib/sealbox.ts'
	import { mailtoHref } from '#lib/share.ts'
	import {
		approxChars,
		shortcutKeys,
		submitOnShortcut,
		textBytes,
	} from '#lib/text.ts'
	import { setTitle } from '#lib/title.svelte.ts'

	// Auth state: the layout calls me() on mount and populates the exported
	// state; authMode and the authenticated flag come from that shared state.
	// $derived.by tracks the $state mutation inside getMe() when me() finishes.
	let meState = $derived.by(() => getMe())
	let authMode = $derived(meState?.authMode ?? '')

	// Defaults and choices follow spec §9 (default 1 view, 24 h; max 100 views, 7 days).
	const expiries = [3600, 4 * 3600, 24 * 3600, 3 * 86400, 7 * 86400]
	const viewChoices = [1, 2, 3, 5, 10]
	// Labels the two choice controls offer; duration() and t() stay reactive,
	// so a language switch rewrites both in place.
	const expiryOptions = $derived(expiries.map(duration))
	const viewOptions = $derived(
		viewChoices.map((n) => (n === 1 ? t('once') : t('times', { n }))),
	)

	let text = $state('')
	let secretField = $state<HTMLTextAreaElement>()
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
	const roomy = new MediaQuery('(min-width: 640px)')
	let usePassword = $state(false)
	let password = $state('')
	let passwordBox = $state<HTMLDivElement>()
	let busy = $state(false)
	let error = $state('')
	// Bumped when the draft changes after a failure: remounting the key brings it
	// back from its failed state to the idle label.
	let actionReset = $state(0)
	let created = $state<Created | null>(null)
	// Whether the created secret was protected with a password. Only this flag
	// survives the form: the password itself is never kept after creation.
	let hadPassword = $state(false)
	let deleted = $state(false)
	// What the reader copied from the ready card.
	let copied = $state({ link: false, linkNoKey: false, key: false })
	// The secret is out of reach for good while its link, or the link and the
	// key apart, was never copied. The manage link is optional: without it the
	// secret still opens, so it does not hold the reader back.
	let linkAtRisk = $derived(
		created !== null &&
			!deleted &&
			!copied.link &&
			!(copied.linkNoKey && copied.key),
	)
	let deletedHeading = $state<HTMLHeadingElement>()
	// The ready card's heading: the create transition lands focus here so the new
	// screen is announced instead of dropping focus on the body (WCAG 2.4.3).
	let readyHeading = $state<HTMLHeadingElement>()
	// Off by default: the manage link is only kept in this browser when the
	// reader ticks the box on the created card.
	let remembered = $state(false)
	let files = $state<PickedFile[]>([])
	let fileError = $state('')
	let limits = $state<Limits | null>(null)
	// True when the last /api/limits call failed: the form says so and offers
	// the retry instead of a Create key that could never submit.
	let limitsFailed = $state(false)
	let uploadProgress = $state<{ done: number; total: number } | null>(null)
	let cancelController = $state<AbortController | null>(null)
	// True when the visitor cancelled a running upload: a hint, not a failure.
	let cancelled = $state(false)
	// True when a create attempt got a 401: the session expired while the user
	// was drafting. The draft stays in memory; the card offers Sign in.
	let sessionExpired = $state(false)

	let bytes = $derived(textBytes(text))
	// The text limit is the server's max_text_bytes (§9); the default only shapes
	// the counter until /api/limits answers, and nothing is submitted before it.
	let maxText = $derived(limits?.max_text_bytes ?? DEFAULT_MAX_TEXT_BYTES)
	let tooLong = $derived(bytes > maxText)
	// Show what is left only near the limit, so the field stays quiet otherwise.
	let nearLimit = $derived(bytes > maxText * 0.8)

	guardLeaving(
		() =>
			linkAtRisk ||
			(created === null && (text.trim() !== '' || files.length > 0)),
	)

	onMount(() => {
		void loadLimits()
	})

	// The document title follows the page state (WCAG 2.4.2): the form, the ready
	// card and the deleted card each name themselves, in the current language.
	// oxlint-disable-next-line no-restricted-globals -- the document title follows the page state and the language; the layout renders it into <title>.
	$effect(() => {
		setTitle(
			created && deleted
				? t('titleDeleted')
				: created
					? t('readyTitle')
					: t('createTitle'),
		)
	})

	/** loadLimits fetches the §9 limits; a failure sets limitsFailed so the
	 * form can offer the retry (the Attach control stays hidden until they load). */
	async function loadLimits() {
		limitsFailed = false
		try {
			limits = await fetchLimits()
		} catch {
			limits = null
			limitsFailed = true
		}
	}

	/** setRemembered keeps (or drops) this secret's manage link in this browser.
	 * The share link and the key never reach storage. */
	function setRemembered(on: boolean) {
		if (!created) return
		remembered = on
		if (on) remember(entryFromCreated(created))
		else forget(created.manageLink)
	}

	/** onPasswordToggle opens the password field as soon as the switch turns on,
	 * so the reader types into it instead of pressing a second closed key. */
	function onPasswordToggle(e: Event) {
		const input = e.currentTarget as HTMLInputElement
		usePassword = input.checked
		if (usePassword) {
			void focusAfterRender(() => passwordBox?.querySelector('input'))
		}
	}

	// The open password field carries the same required flag and description as
	// the switch: the hint explains why it is needed and the missing notice sits
	// beside it (WCAG 3.3.1, 1.3.1).
	// oxlint-disable-next-line no-restricted-globals -- aurora's PasswordField takes no description or required props yet, so the rendered input is wired once it exists.
	$effect(() => {
		const input = passwordBox?.querySelector<HTMLInputElement>('input')
		if (!input) return
		input.required = usePassword
		input.setAttribute(
			'aria-describedby',
			passwordMissing ? 'password-required password-hint' : 'password-hint',
		)
	})

	// The email handover: a mailto: URL built from the link, so no server sends
	// anything and the message is the reader's own.
	let mailto = $derived(
		created
			? mailtoHref(
					{
						subject: t('emailSubject'),
						intro: t('emailIntro'),
						note: t('emailNote'),
						passwordNote: hadPassword ? t('emailPasswordNote') : undefined,
					},
					created.link,
				)
			: '',
	)

	// Text stays optional when at least one file is attached.
	let fileViolation = $derived(limits ? checkLimits(files, limits) : null)
	let passwordMissing = $derived(usePassword && password.length === 0)
	let canSubmit = $derived(
		limits !== null &&
			(text.trim().length > 0 || files.length > 0) &&
			!tooLong &&
			!busy &&
			fileViolation === null &&
			!passwordMissing,
	)

	/** onSubmit keeps the form's own Ctrl+Enter shortcut working: the aurora key
	 * is the submit control, so this only forwards. */
	function onSubmit(e: SubmitEvent) {
		e.preventDefault()
		void submit()
	}

	/** submit creates the secret; false puts the aurora key in its failure state.
	 * It sends what the form holds now, so the fields are locked until it ends:
	 * anything typed in between would be cleared with the form. */
	async function submit(): Promise<boolean> {
		if (!canSubmit || !limits) return false
		busy = true
		error = ''
		fileError = ''
		cancelled = false
		cancelController = new AbortController()
		uploadProgress = files.length > 0 ? { done: 0, total: files.length } : null
		sessionExpired = false
		try {
			// The file bytes stay on disk until each upload: createSecret reads,
			// encrypts and uploads one file at a time, so only one plaintext and
			// one encrypted blob are in memory together (spec §3.6).
			const protectedSecret = usePassword && password !== ''
			const inputs: FileInput[] = files.map((f) => ({
				fileId: f.fileId,
				name: f.file.name,
				type: f.file.type,
				size: f.file.size,
				paddedSize: f.paddedSize,
				file: f.file,
			}))
			created = await createSecret(
				text,
				views,
				expiry,
				protectedSecret ? password : '',
				{
					files: inputs,
					onProgress: (done, total) => {
						uploadProgress = { done, total }
					},
					signal: cancelController.signal,
				},
			)
			hadPassword = protectedSecret
			text = ''
			password = ''
			files = []
			// The form is replaced by the ready card: focus its heading so the
			// transition is announced (WCAG 2.4.3, 4.1.3).
			void focusAfterRender(() => readyHeading)
		} catch (err) {
			// The visitor pressed Cancel: a hint, not "could not create" or a
			// failure. Remount the key so it returns to its idle label (WCAG 4.1.3).
			if (err instanceof DOMException && err.name === 'AbortError') {
				cancelled = true
				actionReset++
				return true
			}
			// Session expired mid-draft: the card keeps the text and offers Sign in.
			const f = failure(err, 'createFailed')
			sessionExpired = f.sessionExpired
			error = f.message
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

	/** clearFailure drops the old error and the key's failed state as soon as the
	 * person edits the draft, so the page never keeps contradicting the form. */
	function clearFailure() {
		if (error === '' && !cancelled) return
		error = ''
		cancelled = false
		actionReset++
	}

	/** doBurn uses the same manage capability as the manage page. The hold
	 * sheet is the only caller, so a click can never delete by accident. It
	 * returns the outcome so the sheet waits and leaves only when it worked. */
	async function doBurn(): Promise<boolean> {
		if (!created) return false
		error = ''
		try {
			await burn(created.id, created.manageToken)
			// A burned secret has no status worth remembering.
			forget(created.manageLink)
			remembered = false
			deleted = true
			await tick()
			deletedHeading?.focus()
			return true
		} catch (err) {
			error = deleteFailure(err)
			return false
		}
	}

	function reset() {
		if (linkAtRisk && !confirmLeave()) return
		copied = { link: false, linkNoKey: false, key: false }
		created = null
		hadPassword = false
		deleted = false
		error = ''
		cancelled = false
		remembered = false
		usePassword = false
		files = []
		fileError = ''
	}
</script>

{#if created && deleted}
	<section class="card flow appear" aria-labelledby="deleted-title">
		<div class="head">
			<span class="badge badge-soft">{t('stateBurned')}</span>
			<h1
				id="deleted-title"
				class="deleted-title"
				tabindex="-1"
				bind:this={deletedHeading}
			>
				{t('deleted')}
			</h1>
			<p class="lead">{t('deletedLead')}</p>
		</div>
		<div class="key-wrap">
			<ActionKey label={t('newSecret')} onrun={reset}>
				{#snippet icon()}<Icon name="plus" />{/snippet}
			</ActionKey>
		</div>
	</section>
{:else if created}
	<section class="card flow appear" aria-labelledby="ready-title">
		<div class="head">
			<h1 id="ready-title" tabindex="-1" bind:this={readyHeading}>
				{t('readyTitle')}
			</h1>
			<p class="lead">
				{t(hadPassword ? 'readyLeadPassword' : 'readyLead', {
					views:
						created.views === 1
							? t('readyOnce')
							: t('readyTimes', { n: created.views }),
					when: formatDateTime(created.expiresAt),
				})}
			</p>
		</div>

		<CopyField
			id="link"
			label={t('copyLink')}
			value={created.link}
			primary
			oncopied={() => (copied.link = true)}
		/>
		{#if hadPassword}<p class="hint">{t('readyPasswordHint')}</p>{/if}

		<div class="share">
			<QrShare text={created.link} id="qr-link" />
			<!-- A new tab: a mail client that lives on the web would replace this
				page, and with it the links that are shown only once. -->
			<a class="cta" href={mailto} target="_blank" rel="noopener">
				<Icon name="mail" />{t('shareByEmail')}
			</a>
		</div>
		<p class="hint share-hint">{t('emailHint')}</p>

		<div class="manage">
			<CopyField
				id="manage"
				label={t('manageTitle')}
				value={created.manageLink}
			/>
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
				<CopyField
					id="link-no-key"
					label={t('linkNoKey')}
					value={created.linkNoKey}
					oncopied={() => (copied.linkNoKey = true)}
				/>
				<CopyField
					id="key-only"
					label={t('keyOnly')}
					value={created.key}
					oncopied={() => (copied.key = true)}
				/>
			</div>
		</details>

		<hr class="rule" />
		<div class="created-actions">
			<ActionKey label={t('newSecret')} onrun={reset}>
				{#snippet icon()}<Icon name="plus" />{/snippet}
			</ActionKey>
			<ConfirmSheet
				label={t('deleteNow')}
				title={t('deleteConfirm')}
				message=""
				holdLabel={t('holdToDelete')}
				holdHint={t('holdHint')}
				armedLabel={t('pressAgainToDelete')}
				doneLabel={t('stateBurned')}
				pendingLabel={t('deleting')}
				failedLabel={error || t('deleteFailed')}
				cancelLabel={t('cancel')}
				onleave={doBurn}
				contained
				modal
			>
				{#snippet icon()}<Icon name="trash" />{/snippet}
			</ConfirmSheet>
		</div>
	</section>
{:else if authMode && !sessionExpired && !meState?.authenticated}
	<SignIn {authMode} returnTo="/" />
{:else}
	<div class="page">
		<form
			class="card flow appear"
			onsubmit={onSubmit}
			aria-labelledby="create-title"
			novalidate
		>
			<div class="head">
				<h1 id="create-title">{t('createTitle')}</h1>
				<p class="lead">{t('createLead')}</p>
			</div>

			<div class="body">
				<div class="secret-block">
					<label class="field-label" for="secret">{t('secretLabel')}</label>
					<textarea
						id="secret"
						class="textarea mono secret"
						bind:value={text}
						bind:this={secretField}
						placeholder={t('secretPlaceholder')}
						rows="5"
						spellcheck="false"
						autocomplete="off"
						readonly={busy}
						aria-invalid={tooLong}
						aria-describedby={
							tooLong ? 'secret-error' : nearLimit ? 'secret-left' : undefined
						}
						onkeydown={submitOnShortcut}
						oninput={clearFailure}
						required={files.length === 0}
					></textarea>
					{#if tooLong}
						<p id="secret-error" class="hint danger">
							{t('tooLong', {
								n: Math.max(1, approxChars(text, bytes - maxText)),
							})}
						</p>
					{:else if nearLimit}
						<p id="secret-left" class="hint tabular">
							{t('charsLeft', { n: approxChars(text, maxText - bytes) })}
						</p>
					{/if}
					<!-- The value generator sits right under the field it fills: it draws
					 the value in this page and writes it into the textarea. -->
					<div class="generator lockable" inert={busy}>
						<Generator bind:value={text} focusTarget={() => secretField} />
					</div>
				</div>

				{#if limits}
					<Attach bind:files {limits} locked={busy} onedit={clearFailure} />
				{/if}

				<div class="options lockable" inert={busy}>
					<div class="option">
						<span class="field-label">{t('expiresLabel')}</span>
						<Select
							label=""
							ariaLabel={t('expiresLabel')}
							options={expiryOptions}
							value={expiryOptions[expiryIndex]}
							onchange={(v) =>
								(expiryIndex = Math.max(0, expiryOptions.indexOf(v)))
							}
						/>
					</div>
					<div class="option">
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
									indicator="plain"
								/>
							</div>
						{:else}
							<Select
								label=""
								ariaLabel={t('viewsLabel')}
								options={viewOptions}
								value={viewOptions[viewsIndex] ?? ''}
								onchange={(v) =>
									(viewsIndex = Math.max(0, viewOptions.indexOf(v)))
								}
							/>
						{/if}
					</div>
					<div class="toggle-wrap">
						<label class="password-toggle">
							<input
								class="toggle toggle-primary toggle-lg"
								type="checkbox"
								checked={usePassword}
								onchange={onPasswordToggle}
							/>
							<span>
								{t('passwordLabel')}{' '}<span class="opt">
									({usePassword
										? t('passwordMandatory')
										: t('passwordOptional')})
								</span>
							</span>
						</label>
					</div>
				</div>

				{#if usePassword}
					<div
						class="pw lockable"
						inert={busy}
						bind:this={passwordBox}
						oninput={clearFailure}
					>
						<PasswordField
							label={t('passwordLabel')}
							closedLabel={t('passwordLabel')}
							showLabel={t('passwordShow')}
							hideLabel={t('passwordHide')}
							strengthWords={[
								t('strengthWeak'),
								t('strengthFair'),
								t('strengthGood'),
								t('strengthStrong'),
							]}
							bind:value={password}
							autocomplete="new-password"
							strength={false}
							width={280}
						/>
						{#if passwordMissing}
							<p class="hint" id="password-required">{t('passwordRequired')}</p>
						{/if}
						<p class="hint" id="password-hint">{t('passwordHint')}</p>
					</div>
				{/if}

				{#if error}
					<p class="alert alert-error alert-soft" role="alert">
						<Icon name="alert" />{error}
					</p>
				{/if}
				{#if cancelled}
					<p class="hint" role="status">{t('createCancelled')}</p>
				{/if}

				{#if uploadProgress}
					<div class="upload-progress" role="status" aria-live="polite">
						<progress
							value={uploadProgress.done}
							max={uploadProgress.total}
							aria-label={t('uploadProgress')}
						></progress>
						<span class="progress-text">
							{uploadProgress.done < uploadProgress.total
								? t('uploadingFile', {
										name: files[uploadProgress.done]?.file.name ?? '',
									})
								: t('finishing')}
						</span>
						<ActionKey label={t('cancel')} onrun={cancelUpload}>
							{#snippet icon()}<Icon name="x" />{/snippet}
						</ActionKey>
					</div>
				{/if}
				{#if sessionExpired}
					<a class="cta" href="/auth/login?return_to=/">
						<Icon name="shield" />{t('signInButton')}
					</a>
				{:else if limitsFailed}
					<p class="alert alert-error alert-soft" role="alert">
						<Icon name="alert" />{t('limitsFailed')}
					</p>
					<div class="key-wrap">
						<ActionKey label={t('tryAgain')} onrun={loadLimits}>
							{#snippet icon()}<Icon name="refresh" />{/snippet}
						</ActionKey>
					</div>
				{:else}
					<div class="key-wrap main-key" data-testid="create-submit">
						{#key actionReset}
							<!-- The ready heading takes focus on success and the cancelled
						     notice has its own status, so the key adds no success message. -->
							<ActionKey
								label={t('createButton')}
								savingLabel={t('creating')}
								savedLabel=""
								failedLabel={t('actionFailed')}
								retryLabel={t('tryAgain')}
								onrun={submit}
								variant="primary"
								disabled={!canSubmit && !busy}
								ariaDescribedBy="create-shortcut"
							/>
						{/key}
					</div>
					<p class="shortcut" id="create-shortcut">
						{t('shortcut', { keys: shortcutKeys() })}
					</p>
				{/if}
				<p class="instead">
					<a href="/request">{t('requestInstead')}</a>
					{#if brandingData.intro === 'full'}
						<a href="#agents">{t('introAgentNav')}</a>
					{/if}
				</p>
			</div>
		</form>
		{#if brandingData.intro !== 'off'}
			<Intro mode={brandingData.intro} />
		{/if}
	</div>
{/if}

<style>
	/* The form keeps its card; the explainer is a second one below it. */
	.page {
		display: flex;
		flex-direction: column;
		gap: var(--space-5);
		width: 100%;
		max-width: 1080px;
		min-width: 0;
	}
	/* The card's own rhythm: what the page says, then the form itself. */
	.head {
		display: grid;
		gap: 0;
		min-width: 0;
	}
	.head .lead {
		margin-top: var(--space-2);
	}
	/* One column, one order at every width. */
	.body {
		display: grid;
		grid-template-columns: minmax(0, 1fr);
		gap: var(--space-4);
		min-width: 0;
	}
	.secret-block {
		min-width: 0;
	}
	.secret {
		resize: vertical;
		min-height: 8.75rem;
	}
	.generator {
		margin-top: var(--space-3);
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
		margin-top: var(--space-3);
	}
	.danger {
		color: var(--danger);
	}
	/* The three options keep their order and wrap to the next line when the
	 * row runs out of room; on a wide card they spread across the row. */
	.options {
		display: flex;
		flex-wrap: wrap;
		align-items: flex-end;
		gap: var(--space-4) var(--space-6);
		min-width: 0;
	}
	@media (min-width: 900px) {
		.options {
			justify-content: space-between;
		}
	}
	.option {
		min-width: 0;
	}
	/* The chosen view count is a setting, not the next step: a neutral pill
	 * leaves the brand fill to the Create key. The extra classes outrank the
	 * brand pill the layout gives every segmented control. */
	.wide :global(.px .tray .ind.plain) {
		background: var(--text-muted);
	}
	.wide :global(.px .tray .seg.on .st) {
		color: var(--surface);
	}
	.password-toggle {
		display: inline-flex;
		align-items: center;
		gap: var(--space-3);
		min-height: 2.75rem;
		font-size: var(--text-label);
		line-height: 1.4;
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
	.opt {
		font-weight: 400;
		color: var(--text-faint);
	}
	.pw {
		margin-top: calc(-1 * var(--space-2));
	}
	/* The switch above already names the field; hide the component's own
	 * label while the field is open so no second Password label appears. */
	.pw :global(.px.open .l) {
		display: none;
	}
	.more {
		border-top: 1px solid var(--line);
		margin: 0 calc(-1 * var(--space-6));
		padding: 0 var(--space-6);
	}
	@media (max-width: 639px) {
		.more {
			margin: 0 calc(-1 * var(--space-4));
			padding: 0 var(--space-4);
		}
	}
	.manage .hint {
		margin-top: var(--space-2);
	}
	/* The two ways to hand the link to someone else: the code for a phone, the
	 * mailto for the person's inbox. */
	.share {
		display: flex;
		/* The row grows when the code opens: the email link stays on top. */
		align-items: flex-start;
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
		gap: var(--space-3);
		min-height: 2.75rem;
		margin-top: var(--space-2);
		font-size: var(--text-label);
		line-height: 1.4;
		font-weight: 500;
		cursor: pointer;
	}
	.remember .checkbox {
		flex: none;
		width: 1.5rem;
		height: 1.5rem;
		border: 2px solid var(--control-border);
		border-radius: 0.25rem;
		background-color: var(--surface);
		--input-color: var(--control-border);
	}
	.remember .checkbox:checked {
		background-color: var(--brand);
		border-color: var(--control-border);
		color: var(--brand-contrast);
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
	.more summary {
		display: flex;
		align-items: center;
		gap: var(--space-3);
		min-height: 2.75rem;
		padding: var(--space-3) 0;
		font-size: var(--text-body);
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
		gap: var(--space-3);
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
		font-size: var(--text-caption);
		color: var(--text-muted);
	}
	.instead {
		display: flex;
		flex-wrap: wrap;
		justify-content: center;
		gap: 0 var(--space-5);
		margin-top: calc(-1 * var(--space-2));
	}
	.instead a {
		font-size: var(--text-body);
		color: var(--text-faint);
		text-decoration: none;
	}
	@media (pointer: coarse), (max-width: 639px) {
		.instead a {
			display: inline-flex;
			align-items: center;
			min-height: 2.75rem;
		}
	}
	@media (hover: hover) {
		.instead a:hover {
			color: var(--text-muted);
		}
	}
</style>
