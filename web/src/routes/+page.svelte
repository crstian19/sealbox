<script lang="ts">
import CopyField from '#lib/CopyField.svelte'
import Icon from '#lib/Icon.svelte'
import { duration, t } from '#lib/i18n.svelte.ts'
import { type Created, createSecret, RateLimited } from '#lib/sealbox.ts'

// Defaults and choices follow spec §9 (default 1 view, 24 h; max 100 views, 7 days).
const MAX_TEXT = 65536
const expiries = [3600, 4 * 3600, 24 * 3600, 3 * 86400, 7 * 86400]
const viewChoices = [1, 2, 3, 5, 10]

let text = $state('')
let expiry = $state(24 * 3600)
let views = $state(1)
let usePassword = $state(false)
let password = $state('')
let busy = $state(false)
let error = $state('')
let created = $state<Created | null>(null)

let tooLong = $derived(new TextEncoder().encode(text).length > MAX_TEXT)
let canSubmit = $derived(
	text.trim().length > 0 &&
		!tooLong &&
		!busy &&
		(!usePassword || password.length > 0),
)

async function submit(e: SubmitEvent) {
	e.preventDefault()
	if (!canSubmit) return
	busy = true
	error = ''
	try {
		created = await createSecret(
			text,
			views,
			expiry,
			usePassword ? password : '',
		)
		text = ''
		password = ''
	} catch (err) {
		error =
			err instanceof RateLimited
				? t('tooMany', { s: err.retryAfter })
				: t('createFailed')
	} finally {
		busy = false
	}
}

function reset() {
	created = null
	usePassword = false
}

const fmtWhen = (d: Date) =>
	new Intl.DateTimeFormat(undefined, {
		dateStyle: 'medium',
		timeStyle: 'short',
	}).format(d)
</script>

{#if created}
	<section class="card stack" aria-labelledby="ready-title">
		<div>
			<h1 id="ready-title">{t('readyTitle')}</h1>
			<p class="lead">
				{t('readyLead', {
					views: created.views === 1 ? t('readyOnce') : t('readyTimes', { n: created.views }),
					when: fmtWhen(created.expiresAt),
				})}
			</p>
		</div>

		<CopyField id="link" label={t('copyLink')} value={created.link} primary />

		<details class="more">
			<summary><Icon name="key" />{t('splitTitle')}</summary>
			<div class="stack inner">
				<p class="hint">{t('splitLead')}</p>
				<CopyField id="link-no-key" label={t('linkNoKey')} value={created.linkNoKey} />
				<CopyField id="key-only" label={t('keyOnly')} value={created.key} />
			</div>
		</details>

		<details class="more">
			<summary><Icon name="eye" />{t('manageTitle')}</summary>
			<div class="stack inner">
				<p class="hint">{t('manageLead')}</p>
				<CopyField id="manage" label={t('manageTitle')} value={created.manageLink} />
			</div>
		</details>

		<hr class="divider" />
		<button class="btn btn-secondary" type="button" onclick={reset}>{t('newSecret')}</button>
	</section>
{:else}
	<form class="card stack" onsubmit={submit} aria-labelledby="create-title" novalidate>
		<div>
			<h1 id="create-title">{t('createTitle')}</h1>
			<p class="lead">{t('createLead')}</p>
		</div>

		<div>
			<label class="label" for="secret">{t('secretLabel')}</label>
			<textarea
				id="secret"
				class="input mono secret"
				bind:value={text}
				placeholder={t('secretPlaceholder')}
				rows="7"
				spellcheck="false"
				autocomplete="off"
				aria-invalid={tooLong}
				aria-describedby={tooLong ? 'secret-error' : undefined}
				required
			></textarea>
			{#if tooLong}
				<p id="secret-error" class="hint danger">{t('tooLong', { n: MAX_TEXT })}</p>
			{/if}
		</div>

		<div class="options">
			<div>
				<label class="label" for="expiry">{t('expiresLabel')}</label>
				<select id="expiry" class="select" bind:value={expiry}>
					{#each expiries as s (s)}
						<option value={s}>{duration(s)}</option>
					{/each}
				</select>
			</div>
			<div>
				<label class="label" for="views">{t('viewsLabel')}</label>
				<select id="views" class="select" bind:value={views}>
					{#each viewChoices as n (n)}
						<option value={n}>{n === 1 ? t('once') : t('times', { n })}</option>
					{/each}
				</select>
			</div>
		</div>

		<div>
			<label class="toggle">
				<input type="checkbox" bind:checked={usePassword} />
				<span class="switch" aria-hidden="true"></span>
				<span>{t('passwordLabel')} <span class="opt">({t('passwordOptional')})</span></span>
			</label>
			{#if usePassword}
				<div class="pw">
					<label class="sr-only" for="password">{t('passwordLabel')}</label>
					<input id="password" class="input" type="password" bind:value={password} autocomplete="new-password" aria-describedby="pw-hint" />
					<p id="pw-hint" class="hint">{t('passwordHint')}</p>
				</div>
			{/if}
		</div>

		{#if error}
			<p class="error" role="alert"><Icon name="alert" />{error}</p>
		{/if}

		<button class="btn btn-primary btn-block" type="submit" disabled={!canSubmit} aria-busy={busy}>
			{#if busy}<span class="spinner" aria-hidden="true"></span>{t('creating')}{:else}<Icon name="lock" />{t('createButton')}{/if}
		</button>
	</form>
{/if}

<style>
	.secret {
		resize: vertical;
		min-height: 140px;
	}
	.danger {
		color: var(--danger);
	}
	.options {
		display: grid;
		grid-template-columns: 1fr 1fr;
		gap: 16px;
	}
	@media (max-width: 480px) {
		.options {
			grid-template-columns: 1fr;
		}
	}
	.toggle {
		display: inline-flex;
		align-items: center;
		gap: 10px;
		font-size: 14px;
		font-weight: 500;
		cursor: pointer;
	}
	.toggle input {
		position: absolute;
		opacity: 0;
		width: 1px;
		height: 1px;
	}
	.switch {
		width: 32px;
		height: 18px;
		border-radius: 999px;
		background: var(--border-strong);
		position: relative;
		transition: background-color 0.2s ease;
		flex: none;
	}
	.switch::after {
		content: '';
		position: absolute;
		top: 2px;
		left: 2px;
		width: 14px;
		height: 14px;
		border-radius: 50%;
		background: var(--surface);
		box-shadow: 0 1px 2px oklch(0 0 0 / 0.25);
		transition: transform 0.2s cubic-bezier(0.2, 0.8, 0.2, 1);
	}
	.toggle input:checked + .switch {
		background: var(--brand);
	}
	.toggle input:checked + .switch::after {
		transform: translateX(14px);
	}
	.toggle input:focus-visible + .switch {
		outline: 2px solid var(--brand);
		outline-offset: 2px;
	}
	.opt {
		font-weight: 400;
		color: var(--text-faint);
	}
	.pw {
		margin-top: 12px;
	}
	.more {
		border: 1px solid var(--border);
		border-radius: var(--radius-sm);
	}
	.more summary {
		display: flex;
		align-items: center;
		gap: 10px;
		padding: 12px 14px;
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
		padding: 0 14px 14px;
		gap: 14px;
	}
	.more .hint {
		margin-top: 0;
	}
</style>
