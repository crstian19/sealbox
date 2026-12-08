<script lang="ts">
import '../app.css'
import { getMe, logout, me } from '#lib/auth.svelte.ts'
import { brandingData, loadBranding } from '#lib/branding.svelte.ts'
import Icon from '#lib/Icon.svelte'
import { i18n, LANGS, type Lang, setLang, t } from '#lib/i18n.svelte.ts'
import Mark from '#lib/Mark.svelte'

let { children } = $props()

// Start the branding fetch as soon as the layout module runs, before the
// first paint: fire-and-forget, brandingData updates reactively when it
// arrives, and the defaults keep the page correct if it fails.
loadBranding()

// Auth: me() runs at startup and updates the exported state. The header
// reads it reactively via getMe().
me()

/** truncateEmail shortens a long email for the header display. */
function truncateEmail(email: string): string {
	if (email.length <= 32) return email
	const [local, domain] = email.split('@')
	if (!local || !domain) return email
	return `${local.substring(0, 8)}…@${domain.substring(0, 10)}…`
}

/** auth state derived from getMe(): $derived.by tracks the $state mutation
 * inside getMe() when me() finishes (a plain $derived(getMe()) would not). */
let auth = $derived.by(() => getMe())
</script>

<svelte:head>
	<title>{brandingData.name}</title>
	<meta name="referrer" content="no-referrer" />
	{#if brandingData.hasFavicon}
		<link rel="icon" href="/brand/favicon" />
	{/if}
	<link rel="stylesheet" href="/brand.css" />
</svelte:head>
<div class="shell">
	<header>
		<a class="brand" href="/" aria-label={brandingData.name}>
			{#if brandingData.hasLogo}
				<img src="/brand/logo" alt={brandingData.name} width="22" height="22" />
			{:else}
				<span class="mark"><Mark /></span>
			{/if}
			<span>{brandingData.name}</span>
		</a>
		<div class="controls">
			{#if auth && auth.authenticated && auth.email}
				<span class="email" title={auth.email}>{truncateEmail(auth.email)}</span>
				<button class="btn btn-secondary btn-sm" type="button" onclick={() => logout()}>
					{t('signOut')}
				</button>
			{:else if auth && !auth.authenticated}
				<a class="sign-in-link" href="/auth/login?return_to=/">{t('signInButton')}</a>
			{/if}
			<label class="lang">
				<span class="sr-only">{t('language')}</span>
				<select value={i18n.lang} onchange={(e) => setLang(e.currentTarget.value as Lang)}>
					{#each LANGS as lang (lang.code)}
						<option value={lang.code}>{lang.label}</option>
					{/each}
				</select>
			</label>
		</div>
	</header>

	<main>
		{@render children()}
	</main>

	<footer>
		{#each brandingData.footerLinks as link, i (i)}
			<a href={link.url} rel="noopener noreferrer">{link.label}</a>
		{/each}
		<span>{t('footer')}</span>
		<a class="sig" href="https://sealbox.fyi" rel="noopener noreferrer"><Mark size={14} />sealbox</a>
	</footer>
</div>

<style>
	.shell {
		min-height: 100dvh;
		display: grid;
		grid-template-rows: auto 1fr auto;
	}
	header {
		display: flex;
		align-items: center;
		justify-content: space-between;
		padding: 20px clamp(16px, 4vw, 40px);
	}
	.brand {
		display: inline-flex;
		align-items: center;
		gap: 10px;
		font-weight: 600;
		font-size: 16px;
		letter-spacing: -0.01em;
		color: var(--text);
		text-decoration: none;
	}
	.mark {
		color: var(--brand);
	}
	.controls {
		display: flex;
		align-items: center;
		gap: 12px;
	}
	.email {
		font-size: 13px;
		color: var(--text-muted);
		max-width: 200px;
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}
	.sign-in-link {
		font-size: 13px;
		color: var(--text-muted);
		text-decoration: none;
		font-weight: 500;
	}
	.btn-sm {
		padding: 4px 12px;
		height: 32px;
		font-size: 13px;
	}
	.lang select {
		appearance: none;
		border: 1px solid var(--border);
		background: var(--surface) url("data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' width='12' height='12' fill='none' stroke='%23888' stroke-width='1.5'%3E%3Cpath d='m3 4.5 3 3 3-3'/%3E%3C/svg%3E") no-repeat right 10px center;
		border-radius: var(--radius-sm);
		padding: 6px 30px 6px 10px;
		font-size: 13px;
		color: var(--text-muted);
		cursor: pointer;
	}
	main {
		display: flex;
		justify-content: center;
		align-items: flex-start;
		padding: clamp(16px, 4vh, 40px) 16px 32px;
	}
	footer {
		display: flex;
		justify-content: center;
		align-items: center;
		gap: 10px;
		flex-wrap: wrap;
		padding: 16px 16px 24px;
		font-size: 13px;
		color: var(--text-faint);
	}
	.sig {
		display: inline-flex;
		align-items: center;
		gap: 5px;
		color: var(--text-muted);
		text-decoration: none;
		font-weight: 500;
	}
	@media (hover: hover) {
		.sig:hover {
			color: var(--text);
		}
	}
	.mark {
		display: inline-flex;
	}
	.sr-only {
		position: absolute;
		width: 1px;
		height: 1px;
		overflow: hidden;
		clip: rect(0 0 0 0);
		white-space: nowrap;
	}
</style>
