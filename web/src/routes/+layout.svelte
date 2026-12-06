<script lang="ts">
import '../app.css'
import { i18n, type Lang, setLang, t } from '#lib/i18n.svelte.ts'

let { children } = $props()
</script>

<svelte:head>
	<title>{t('appName')}</title>
	<meta name="referrer" content="no-referrer" />
</svelte:head>

<div class="shell">
	<header>
		<a class="brand" href="/" aria-label={t('appName')}>
			<svg class="mark" width="22" height="22" viewBox="0 0 24 24" aria-hidden="true">
				<rect x="3" y="5" width="18" height="14" rx="3" fill="none" stroke="currentColor" stroke-width="1.6" />
				<path d="M3.8 6.5 12 13l8.2-6.5" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linejoin="round" />
			</svg>
			<span>{t('appName')}</span>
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
		{t('footer')} · <a href="https://sealbox.fyi" rel="noopener noreferrer">sealbox</a>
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
		padding: clamp(16px, 6vh, 64px) 16px 48px;
	}
	footer {
		text-align: center;
		padding: 24px 16px 32px;
		font-size: 13px;
		color: var(--text-faint);
	}
	footer a {
		color: inherit;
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
