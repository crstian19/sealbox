<script lang="ts">
import '../app.css'
import ActionKey from '#lib/ActionKey.svelte'
import { getMe, logout, me } from '#lib/auth.svelte.ts'
import {
	brandingData,
	DEFAULT_BRAND_NAME,
	loadBranding,
} from '#lib/branding.svelte.ts'
import DotField from '#lib/DotField.svelte'
import Icon from '#lib/Icon.svelte'
import { i18n, LANGS, type Lang, setLang, t } from '#lib/i18n.svelte.ts'
import Logo from '#lib/Logo.svelte'
import ThemePicker from '#lib/ThemePicker.svelte'
import { initTheme } from '#lib/theme/theme.svelte.ts'
import { docTitle } from '#lib/title.svelte.ts'

let { children } = $props()

// Start the branding fetch as soon as the layout module runs, before the
// first paint: fire-and-forget, brandingData updates reactively when it
// arrives, and the defaults keep the page correct if it fails.
loadBranding()

// The Material You palette: apply the stored seed before the first paint.
initTheme()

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
	<title>
		{docTitle.title ? `${docTitle.title} · ${brandingData.name}` : brandingData.name}
	</title>
	<meta name="referrer" content="no-referrer" />
	{#if brandingData.hasFavicon}
		<link rel="icon" href="/brand/favicon" />
	{/if}
	<link rel="stylesheet" href="/brand.css" />
</svelte:head>
<DotField />
<div class="shell">
	<a class="skip-link" href="#main">{t('skipToContent')}</a>
	<header class="navbar">
		<a class="brand" href="/" aria-label={brandingData.name}>
			{#if brandingData.hasLogo}
				<img src="/brand/logo" alt={brandingData.name} width="22" height="22" />
				<span>{brandingData.name}</span>
			{:else if brandingData.name === DEFAULT_BRAND_NAME}
				<!-- The sealbox instance: the lockup already says the name. -->
				<span class="lockup"><Logo variant="lockup" height={44} /></span>
			{:else}
				<!-- A branded name with no logo: the sealbox mark stays, the
				     name is theirs. -->
				<span class="mark"><Logo height={22} /></span>
				<span>{brandingData.name}</span>
			{/if}
		</a>
		<nav class="controls" aria-label={t('headerNav')}>
			<a
				class="recent"
				href="/recent"
				aria-label={t('recentLink')}
				data-testid="recent-link"
			>
				<Icon name="clock" />
				<span class="recent-label">{t('recentLink')}</span>
			</a>
			{#if auth && auth.authenticated && auth.email}
				<span class="email" title={auth.email}>{truncateEmail(auth.email)}</span>
				<ActionKey label={t('signOut')} onrun={() => logout()} />
			{:else if auth && !auth.authenticated}
				<a class="sign-in-link" href="/auth/login?return_to=/">{t('signInButton')}</a>
			{/if}
			<ThemePicker />
			<label class="lang">
				<span class="sr-only">{t('language')}</span>
				<select
					class="select lang-select"
					value={i18n.lang}
					onchange={(e) => setLang(e.currentTarget.value as Lang)}
				>
					{#each LANGS as lang (lang.code)}
						<option value={lang.code}>{lang.label}</option>
					{/each}
				</select>
			</label>
		</nav>
	</header>

	<main id="main" tabindex="-1">
		{@render children()}
	</main>

	<footer class="footer">
		{#each brandingData.footerLinks as link, i (i)}
			<a href={link.url} rel="noopener noreferrer">{link.label}</a>
		{/each}
		<span>{t('footer')}</span>
		<a class="sig" href="https://sealbox.fyi" rel="noopener noreferrer"><Logo variant="tile" height={16} />sealbox</a>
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
		min-height: 66px;
		padding: 12px clamp(16px, 3vw, 32px) 10px;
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
	/* The mark files keep their own colours, so neither box may tint or
	 * shrink them: the artwork is the approved one, never redrawn here. */
	.lockup,
	.mark {
		display: inline-flex;
		flex: none;
	}
	.lockup :global(svg) {
		height: 44px;
		width: auto;
	}
	.mark :global(svg) {
		height: 32px;
		width: auto;
	}
	.brand img {
		height: 36px;
		width: auto;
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
	/* The way back to the manage links kept in this browser. The label goes at
	 * narrow widths so the brand keeps its room; the anchor keeps the name for
	 * a screen reader either way. */
	.recent {
		display: inline-flex;
		align-items: center;
		gap: 6px;
		min-height: 44px;
		padding: 0 6px;
		font-size: 13px;
		font-weight: 500;
		color: var(--text-muted);
		text-decoration: none;
		white-space: nowrap;
	}
	@media (hover: hover) {
		.recent:hover {
			color: var(--text);
		}
	}
	.recent:focus-visible {
		outline: 2px solid var(--brand);
		outline-offset: 2px;
		border-radius: 6px;
	}
	@media (max-width: 519px) {
		.recent-label {
			display: none;
		}
		/* The header has to hold the brand, this link, the theme picker and the
		 * language on one row at 320 px: every gap counts. */
		.recent {
			/* 16 px icon plus 4 px a side: the 24 px minimum target size. */
			padding: 0 4px;
			gap: 4px;
		}
		.controls {
			gap: 4px;
		}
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
		padding: 12px clamp(16px, 3vw, 32px);
	}
	/* The bypass block link: off-screen until it takes focus, then a real
	 * control at the top-left corner over the header (WCAG 2.4.1). */
	.skip-link {
		position: absolute;
		left: -9999px;
		top: 0;
		z-index: 10;
		padding: 10px 16px;
		border-radius: var(--radius-sm);
		background: var(--surface);
		color: var(--text);
		font-size: 14px;
		font-weight: 600;
		text-decoration: none;
		box-shadow: var(--shadow-card);
	}
	.skip-link:focus-visible {
		left: 8px;
		top: 8px;
		outline: 2px solid var(--brand);
		outline-offset: 2px;
	}
	footer {
		display: flex;
		justify-content: center;
		align-items: center;
		gap: 8px 16px;
		flex-wrap: wrap;
		padding: 10px 16px 12px;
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
	.shell :global(.px) :global(.ind:not(.plain)) {
		background: var(--surface);
		box-shadow:
			inset 0 -2px 0 var(--aurora-accent),
			0 1px 2px oklch(0 0 0 / 0.06);
	}
	/* A plain indicator has no glow line to mark the selection, so the pill
	 * itself carries it: the theme primary fill with the on-primary label
	 * colour (the .seg.on rule below), both roles the scheme guarantees as a
	 * pair in every theme and polarity. */
	.shell :global(.px) :global(.ind.plain) {
		background: var(--aurora-accent);
		box-shadow: 0 1px 2px oklch(0 0 0 / 0.06);
	}
	.shell :global(.px) :global(.seg.on .st) {
		color: var(--aurora-on-accent);
	}
	.shell :global(.sheet) {
		box-shadow: var(--shadow-card);
	}

	@media (max-width: 639px) {
		header {
			min-height: 62px;
			padding: 10px 16px 8px;
		}
		.lockup :global(svg) {
			height: 36px;
		}
		.mark :global(svg) {
			height: 28px;
		}
		.brand img {
			height: 30px;
		}
		main {
			padding: 0 0 20px;
		}
		.email {
			display: none;
		}
		footer {
			padding: 10px 16px 14px;
		}
	}

	@media (max-width: 359px) {
		.brand {
			/* The 36 px lockup is about 125 px wide: keep the wordmark whole
			 * and still leave room for the three controls at 320 px. */
			max-width: 126px;
		}
		/* Room for the theme picker and the link to this device in the header at
		 * 320px; the select still shows the language code and its own arrow. */
		.lang-select {
			min-width: 78px;
		}
	}
</style>
