<script lang="ts">
	import { t } from '#lib/i18n.svelte.ts'
	import { setTitle } from '#lib/title.svelte.ts'

	// The document title names the error page (WCAG 2.4.2), in the current
	// language. Nothing from the failed address is shown or put in the title.
	// oxlint-disable-next-line no-restricted-globals -- the document title follows the page state and the language; the layout renders it into <title>.
	$effect(() => {
		setTitle(t('notFoundTitle'))
	})
</script>

<svelte:head>
	<meta name="robots" content="noindex" />
</svelte:head>

<section class="card flow appear" aria-labelledby="not-found-title">
	<div>
		<h1 id="not-found-title">{t('notFoundTitle')}</h1>
		<p class="lead">{t('notFoundLead')}</p>
	</div>
	<a class="cta" href="/">{t('homeLink')}</a>
</section>
