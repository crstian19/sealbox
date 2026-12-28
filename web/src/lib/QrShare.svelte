<!-- A share link as a QR code, closed by default: the code is for handing the
     link to a phone, and a page that turns a secret into a scannable image in
     every screenshot is not what the reader asked for. A <details> gives the
     disclosure for free: keyboard, screen reader and Escape-less collapse all
     come from the platform, and it is not a button, so the aurora rule stays
     intact. -->
<script lang="ts">
	import { t } from './i18n.svelte.ts'
	import { qrGeometry } from './qr.ts'

	let {
		text,
		id,
	}: {
		/** The link to encode, key fragment included: that is what a phone needs. */
		text: string
		/** DOM id of the disclosure, so a page can label or test it. */
		id: string
	} = $props()

	let qr = $derived(qrGeometry(text))
</script>

<details class="qr" {id} data-testid="qr">
	<summary>{t('showQr')}</summary>
	<div class="body">
		<svg
			class="code"
			viewBox={`0 0 ${qr.dim} ${qr.dim}`}
			role="img"
			aria-label={t('qrAlt')}
			shape-rendering="crispEdges"
			data-testid="qr-code"
			width="260"
			height="260"
		>
			<rect class="paper" width={qr.dim} height={qr.dim} />
			{#each qr.runs as run, i (i)}
				<rect class="ink" x={run.x} y={run.y} width={run.w} height="1" />
			{/each}
		</svg>
		<p class="hint">{t('qrHint')}</p>
	</div>
</details>

<style>
	.qr {
		min-width: 0;
	}
	summary {
		display: inline-flex;
		align-items: center;
		gap: 10px;
		min-height: 2.75rem;
		font-size: var(--text-caption);
		line-height: 1.45;
		font-weight: 500;
		color: var(--text);
		cursor: pointer;
		list-style: none;
	}
	summary::-webkit-details-marker {
		display: none;
	}
	summary::after {
		content: '';
		width: 8px;
		height: 8px;
		border-right: 1.5px solid var(--text-faint);
		border-bottom: 1.5px solid var(--text-faint);
		transform: rotate(45deg);
		transition: transform 0.2s ease;
	}
	.qr[open] summary::after {
		transform: rotate(-135deg);
	}
	summary:focus-visible {
		outline: 2px solid var(--brand);
		outline-offset: 3px;
		border-radius: 4px;
	}
	.body {
		display: grid;
		justify-items: start;
		gap: 10px;
		padding: 6px 0 14px;
	}
	/* The code stays dark on light in both themes: an inverted QR code is
	 * outside what many readers accept, and the quiet zone has to be white. */
	.code {
		display: block;
		width: 100%;
		max-width: 260px;
		height: auto;
		aspect-ratio: 1;
		border-radius: 6px;
	}
	.paper {
		fill: #ffffff;
	}
	.ink {
		fill: #000000;
	}
</style>
