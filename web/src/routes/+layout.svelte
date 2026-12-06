<script lang="ts">
import '../app.css'
import { brandingData, loadBranding } from '#lib/branding.svelte.ts'
import { i18n, type Lang, setLang, t } from '#lib/i18n.svelte.ts'
import Mark from '#lib/Mark.svelte'

let { children } = $props()

// Start the branding fetch as soon as the layout module runs, before the
// first paint: fire-and-forget, brandingData updates reactively when it
// arrives, and the defaults keep the page correct if it fails.
loadBranding()
</script>

<svelte:head>
	<title>{brandingData.name}</title>
	<meta name="referrer" content="no-referrer" />
	{#if brandingData.hasFavicon}
		<link rel="icon" href="/brand/favicon" type="image/svg+xml" />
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
		<label class="lang">
			<span class="sr-only">{t('language')}</span>
			<select value={i18n.lang} onchange={(e) => setLang(e.currentTarget.value as Lang)}>
				<option value="en">English</option>
				<option value="es">Español</option>
			</select>
		</label>
	</header>

	<main>
		{@render children()}
	</main>

	<footer>
		{#each brandingData.footerLinks as link (link.url)}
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