<script lang="ts">
import '../app.css'
// One file per direction: deleting a direction is deleting its folder and the
// import line below it (see lib/directions/direction.svelte.ts).
import '#lib/directions/a/a.css'
import '#lib/directions/b/b.css'
import '#lib/directions/c/c.css'
import ActionKey from '#lib/ActionKey.svelte'
import { getMe, logout, me } from '#lib/auth.svelte.ts'
import { brandingData, loadBranding } from '#lib/branding.svelte.ts'
import { startDirection } from '#lib/directions/direction.svelte.ts'
import Icon from '#lib/Icon.svelte'
import { i18n, type Lang, setLang, t } from '#lib/i18n.svelte.ts'
import Mark from '#lib/Mark.svelte'
import ThemePicker from '#lib/ThemePicker.svelte'
import { initTheme } from '#lib/theme/theme.svelte.ts'

let { children } = $props()

// Start the branding fetch as soon as the layout module runs, before the
// first paint: fire-and-forget, brandingData updates reactively when it
// arrives, and the defaults keep the page correct if it fails.
loadBranding()

// The Material You palette: apply the stored seed before the first paint.
initTheme()

// A direction is a development preview picked with ?direction=a|b|c. It
// writes html[data-direction] before the first paint, and does nothing at all
// in a production build.
startDirection()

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
	<header class="navbar">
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
				<ActionKey label={t('signOut')} onrun={() => logout()} />
			{:else if auth && !auth.authenticated}
				<a class="sign-in-link" href="/auth/login?return_to=/">{t('signInButton')}</a>
			{/if}
			<ThemePicker />
			<label class="lang">
				<span class="sr-only">{t('language')}</span>
				<select class="select lang-select" value={i18n.lang} onchange={(e) => setLang(e.currentTarget.value as Lang)}>
					<option value="en">English</option>
					<option value="es">Español</option>
				</select>
			</label>
		</div>
	</header>

	<main>
		{@render children()}
	</main>

	<footer class="footer">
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
		gap: 12px;
		min-height: 72px;
		padding: 12px clamp(16px, 4vw, 40px);
	}
	.brand {
		display: inline-flex;
		align-items: center;
		gap: 10px;
		min-width: 0;
		min-height: 44px;
		font-weight: 650;
		font-size: 16px;
		letter-spacing: -0.01em;
		color: var(--text);
		text-decoration: none;
	}
	.brand > span:last-child {
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}
	.mark {
		color: var(--brand);
	}
	.controls {
		display: flex;
		align-items: center;
		justify-content: flex-end;
		gap: 8px;
		min-width: 0;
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
	.lang-select {
		width: auto;
		min-width: 112px;
		font-size: 13px;
		color: var(--text-muted);
	}
	main {
		display: flex;
		justify-content: center;
		align-items: flex-start;
		min-width: 0;
		padding: clamp(24px, 5vh, 48px) 24px 40px;
	}
	footer {
		display: flex;
		justify-content: center;
		align-items: center;
		gap: 8px 16px;
		flex-wrap: wrap;
		padding: 20px 16px 28px;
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
	/* Keep aurora's motion, but put its controls on the same flat surface
	 * and control geometry as daisyUI. */
	.shell :global(.px) :global(.tray) {
		border-radius: 12px;
		box-shadow: inset 0 0 0 1px var(--aurora-edge);
		backdrop-filter: none;
		-webkit-backdrop-filter: none;
	}
	.shell :global(.px) :global(.ind),
	.shell :global(.px) :global(.seg),
	.shell :global(.px) :global(.key) {
		border-radius: 9px;
	}
	.shell :global(.px) :global(.ind) {
		background: var(--surface);
		box-shadow:
			inset 0 -2px 0 var(--aurora-accent),
			0 1px 2px oklch(0 0 0 / 0.06);
	}
	.shell :global(.sheet) {
		box-shadow: var(--shadow-card);
	}
	.sr-only {
		position: absolute;
		width: 1px;
		height: 1px;
		overflow: hidden;
		clip: rect(0 0 0 0);
		white-space: nowrap;
	}

	@media (max-width: 639px) {
		header {
			min-height: 64px;
			padding: 8px 16px;
		}
		main {
			padding: 0 0 32px;
		}
		.email {
			display: none;
		}
	}

	@media (max-width: 359px) {
		.brand {
			max-width: 150px;
		}
		/* Room for the theme picker in the header at 320px. */
		.lang-select {
			min-width: 88px;
		}
	}
</style>
