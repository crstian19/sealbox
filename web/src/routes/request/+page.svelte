<script lang="ts">
	import { Select } from '@crstian/aurora-ui'
	import ActionKey from '#lib/ActionKey.svelte'
	import { getMe } from '#lib/auth.svelte.ts'
	import CopyField from '#lib/CopyField.svelte'
	import { decode } from '#lib/crypto/index.ts'
	import { failure } from '#lib/errors.ts'
	import { focusAfterRender } from '#lib/focus.ts'
	import Icon from '#lib/Icon.svelte'
	import { duration, t } from '#lib/i18n.svelte.ts'
	import { guardLeaving } from '#lib/leave-guard.ts'
	import QrShare from '#lib/QrShare.svelte'
	import {
		completeRequest,
		loadSuite2,
		type RequestReservation,
		requestLinks,
		reserveRequest,
		ttlChoices,
	} from '#lib/requests.ts'
	import SignIn from '#lib/SignIn.svelte'
	import { NotFound } from '#lib/sealbox.ts'
	import { setTitle } from '#lib/title.svelte.ts'

	// Auth state: the layout calls me() on mount and populates the exported
	// state, like the create page does.
	let meState = $derived.by(() => getMe())
	let authMode = $derived(meState?.authMode ?? '')

	type Step = 'form' | 'ttl' | 'ready'

	let step = $state<Step>('form')
	// The reservation is not secret material, but its creator token can
	// still complete a pending record: it is dropped once the links exist.
	let reserved = $state<RequestReservation | null>(null)
	// The TTL Select keeps only the index inside the choices of the reservation
	// (they arrive with it, §4.3); the seconds derive from it.
	let choices = $state<number[]>([])
	let ttlIndex = $state(0)
	const ttlOptions = $derived(choices.map(duration))
	let ttl = $derived(choices[ttlIndex] ?? 0)
	let links = $state<{ publicLink: string; privateLink: string } | null>(null)
	// The request is useless without either link, and both are shown only once.
	let copied = $state({ publicLink: false, privateLink: false })
	guardLeaving(
		() => links !== null && !(copied.publicLink && copied.privateLink),
	)
	let busy = $state(false)
	let error = $state('')
	// The headings of the cards that replace the form: focus lands on them after
	// each transition so the change is announced (WCAG 2.4.3, 4.1.3).
	let ttlHeading = $state<HTMLHeadingElement>()
	let readyHeading = $state<HTMLHeadingElement>()
	// True when a create attempt got a 401: the session expired while the
	// user was on the page, same handling as the create page.
	let sessionExpired = $state(false)

	/** begin reserves a record; the second card then asks for the TTL (the
	 * cap and the default only become known here, §4.3). */
	/** onBegin and onFinish keep Enter in the fields working: the aurora key is
	 * the submit control, so the forms forward. */
	function onBegin(e: SubmitEvent) {
		e.preventDefault()
		void begin()
	}

	function onFinish(e: SubmitEvent) {
		e.preventDefault()
		void finish()
	}

	// The document title follows the step (WCAG 2.4.2), in the current language.
	// oxlint-disable-next-line no-restricted-globals -- the document title follows the page state and the language; the layout renders it into <title>.
	$effect(() => {
		setTitle(
			step === 'ready'
				? t('requestReadyTitle')
				: step === 'ttl'
					? t('requestTtlTitle')
					: t('requestTitle'),
		)
	})

	async function begin(): Promise<boolean> {
		if (busy) return false
		busy = true
		error = ''
		sessionExpired = false
		try {
			reserved = await reserveRequest()
			choices = ttlChoices(reserved.limits.maxTtlSeconds)
			ttlIndex = Math.max(
				0,
				choices.indexOf(
					Math.min(
						reserved.limits.defaultTtlSeconds,
						reserved.limits.maxTtlSeconds,
					),
				),
			)
			step = 'ttl'
			void focusAfterRender(() => ttlHeading)
			return true
		} catch (err) {
			const f = failure(err, 'requestFailed')
			sessionExpired = f.sessionExpired
			error = f.message
			return false
		} finally {
			busy = false
		}
	}

	/** complete derives M and the whole requester key schedule in the browser
	 * (§4.2), completes the pending record (§4.1) and returns its two links. */
	async function complete(record: RequestReservation) {
		// Lazy import: the HPKE library stays out of the share pages.
		const s2 = await loadSuite2()
		const id = decode(record.idText)
		// M stays in memory only; everything (R, tokens, the key pair)
		// derives from it (§4.2).
		const m = crypto.getRandomValues(new Uint8Array(32))
		const keys = await s2.deriveKeys(m, id)
		await completeRequest(record.idText, record.creatorToken, {
			pk: keys.pk,
			readToken: keys.readToken,
			respondToken: keys.respondToken,
			ttlSeconds: ttl,
		})
		return requestLinks(
			location.origin,
			record.idText,
			s2.publicFragment(keys.hpk, keys.r),
			s2.privateFragment(m),
		)
	}

	/** finish creates the links with the chosen expiry. A reservation lives 15
	 * minutes (§3.1): one that lapsed on this step is replaced, not reported. */
	async function finish(): Promise<boolean> {
		if (busy || !reserved || !ttl) return false
		busy = true
		error = ''
		sessionExpired = false
		try {
			try {
				links = await complete(reserved)
			} catch (err) {
				if (!(err instanceof NotFound)) throw err
				reserved = await reserveRequest()
				links = await complete(reserved)
			}
			// The creator token is useless from here on: drop it.
			reserved = null
			step = 'ready'
			void focusAfterRender(() => readyHeading)
			return true
		} catch (err) {
			const f = failure(err, 'requestFailed')
			sessionExpired = f.sessionExpired
			error = f.message
			return false
		} finally {
			busy = false
		}
	}
</script>

<svelte:head>
	<meta name="robots" content="noindex" />
</svelte:head>

{#if step === 'ready' && links}
	<section class="card flow appear" aria-labelledby="req-ready-title">
		<div>
			<h1 id="req-ready-title" tabindex="-1" bind:this={readyHeading}>
				{t('requestReadyTitle')}
			</h1>
			<p class="lead">{t('requestReadyLead')}</p>
		</div>

		<CopyField
			id="req-public"
			label={t('copyPublicLink')}
			value={links.publicLink}
			primary
			oncopied={() => (copied.publicLink = true)}
		/>
		<p class="hint">{t('publicLinkLead')}</p>
		<QrShare text={links.publicLink} id="qr-public" />

		<div class="private">
			<CopyField
				id="req-private"
				label={t('copyPrivateLink')}
				value={links.privateLink}
				oncopied={() => (copied.privateLink = true)}
			/>
			<p class="hint">{t('privateLinkLead')}</p>
		</div>

		<hr class="rule" />
		<a class="quiet" href="/">{t('shareInstead')}</a>
	</section>
{:else if
	step === 'form' && authMode && !sessionExpired && !meState?.authenticated
}
	<SignIn {authMode} returnTo="/request" />
{:else if step === 'ttl' && reserved}
	<form
		class="card flow appear"
		onsubmit={onFinish}
		aria-labelledby="req-ttl-title"
		novalidate
	>
		<div>
			<h1 id="req-ttl-title" tabindex="-1" bind:this={ttlHeading}>
				{t('requestTtlTitle')}
			</h1>
			<p class="lead">{t('requestTtlLead')}</p>
		</div>

		<div>
			<span class="field-label">{t('expiresLabel')}</span>
			<Select
				label=""
				ariaLabel={t('expiresLabel')}
				options={ttlOptions}
				value={ttlOptions[ttlIndex]}
				onchange={(v) => (ttlIndex = Math.max(0, ttlOptions.indexOf(v)))}
			/>
		</div>

		{#if error}
			<p class="alert alert-error alert-soft" role="alert">
				<Icon name="alert" />{error}
			</p>
		{/if}

		{#if sessionExpired}
			<a class="cta" href="/auth/login?return_to=/request">
				<Icon name="shield" />{t('signInButton')}
			</a>
		{:else}
			<div class="key-wrap main-key" data-testid="ttl-submit">
				<ActionKey
					label={t('requestTtlButton')}
					savingLabel={t('creating')}
					failedLabel={t('actionFailed')}
					retryLabel={t('tryAgain')}
					onrun={finish}
					variant="primary"
				>
					{#snippet icon()}<Icon name="link" />{/snippet}
				</ActionKey>
			</div>
		{/if}
	</form>
{:else}
	<form
		class="card flow appear"
		onsubmit={onBegin}
		aria-labelledby="req-title"
		novalidate
	>
		<div>
			<h1 id="req-title">{t('requestTitle')}</h1>
			<p class="lead">{t('requestLead')}</p>
		</div>

		{#if error}
			<p class="alert alert-error alert-soft" role="alert">
				<Icon name="alert" />{error}
			</p>
		{/if}

		{#if sessionExpired}
			<a class="cta" href="/auth/login?return_to=/request">
				<Icon name="shield" />{t('signInButton')}
			</a>
		{:else}
			<div class="key-wrap main-key" data-testid="request-submit">
				<ActionKey
					label={t('createRequestButton')}
					savingLabel={t('creating')}
					failedLabel={t('actionFailed')}
					retryLabel={t('tryAgain')}
					onrun={begin}
					variant="primary"
				>
					{#snippet icon()}<Icon name="plus" />{/snippet}
				</ActionKey>
			</div>
		{/if}

		<a class="quiet" href="/">{t('shareInstead')}</a>
	</form>
{/if}

<style>
	.private .hint {
		margin-top: 8px;
	}
	.quiet {
		display: inline-flex;
		align-items: center;
		align-self: center;
		justify-self: center;
		min-height: 2.75rem;
		font-size: var(--text-body);
		color: var(--text-faint);
		text-decoration: none;
	}
	@media (hover: hover) {
		.quiet:hover {
			color: var(--text-muted);
		}
	}
</style>
