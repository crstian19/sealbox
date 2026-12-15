<script lang="ts">
import { t } from '#lib/i18n.svelte.ts'
import type { IntroMode } from '#lib/intro.ts'

const REPO_README = 'https://github.com/crstian19/sealbox'

let { mode }: { mode: IntroMode } = $props()
</script>

{#if mode !== 'off'}
	<section class="intro" aria-labelledby="intro-how">
		<div class="intro-section">
			<h2 id="intro-how">{t('introHowTitle')}</h2>
			<ol class="intro-steps">
				<li>{t('introStep1')}</li>
				<li>{t('introStep2')}</li>
				<li>{t('introStep3')}</li>
			</ol>
		</div>

		{#if mode === 'full'}
			<div class="intro-section">
				<h2>{t('introServerTitle')}</h2>
				<div class="server-lists">
					<div class="intro-list-block">
						<h3>{t('introStoresTitle')}</h3>
						<ul>
							<li>{t('introStore1')}</li>
							<li>{t('introStore2')}</li>
							<li>{t('introStore3')}</li>
						</ul>
					</div>
					<div class="intro-list-block">
						<h3>{t('introNeverTitle')}</h3>
						<ul>
							<li>{t('introNever1')}</li>
							<li>{t('introNever2')}</li>
							<li>{t('introNever3')}</li>
						</ul>
					</div>
				</div>
			</div>

			<div class="intro-questions">
				<details>
					<summary>{t('introQ1')}</summary>
					<p>{t('introA1')}</p>
				</details>
				<details>
					<summary>{t('introQ2')}</summary>
					<p>{t('introA2')}</p>
				</details>
				<details>
					<summary>{t('introQ3')}</summary>
					<p>{t('introA3')}</p>
				</details>
				<details>
					<summary>{t('introQ4')}</summary>
					<p>
						{t('introA4Lead')}
						<a href={REPO_README} rel="noopener noreferrer">{t('introA4Link')}</a>
					</p>
				</details>
				<details>
					<summary>{t('introQ5')}</summary>
					<p>
						{t('introA5Lead')}
						<a href={REPO_README} rel="noopener noreferrer">{t('introA5Link')}</a>
					</p>
				</details>
			</div>
		{/if}
	</section>
{/if}

<style>
	.intro {
		display: grid;
		gap: var(--space-6);
		width: 100%;
		max-width: 1080px;
		min-width: 0;
		padding: 0 var(--space-6);
	}
	.intro-section {
		display: grid;
		gap: var(--space-4);
		min-width: 0;
	}
	h2 {
		font-size: var(--text-title);
		line-height: 1.3;
		font-weight: 600;
		letter-spacing: -0.015em;
	}
	h3 {
		font-size: var(--text-label);
		line-height: 1.4;
		font-weight: 600;
		color: var(--text-muted);
	}
	.intro-steps {
		display: grid;
		grid-template-columns: repeat(3, minmax(0, 1fr));
		gap: var(--space-5);
		margin: 0;
		padding: 0;
		list-style: none;
		counter-reset: step;
	}
	.intro-steps li {
		display: grid;
		gap: var(--space-2);
		counter-increment: step;
		font-size: var(--text-body);
		line-height: 1.55;
		max-width: 65ch;
	}
	.intro-steps li::before {
		content: counter(step);
		font-size: var(--text-caption);
		line-height: 1.45;
		font-weight: 600;
		color: var(--text-muted);
		font-variant-numeric: tabular-nums;
	}
	.server-lists {
		display: grid;
		grid-template-columns: repeat(2, minmax(0, 1fr));
		gap: var(--space-6);
		align-items: start;
	}
	.intro-list-block {
		display: grid;
		gap: var(--space-2);
		align-content: start;
		align-items: start;
		min-width: 0;
	}
	ul {
		display: grid;
		gap: var(--space-1);
		margin: 0;
		padding-inline-start: var(--space-5);
		list-style: disc;
	}
	li,
	p {
		font-size: var(--text-body);
		line-height: 1.55;
		max-width: 65ch;
	}
	.intro-questions {
		display: grid;
		border-top: 1px solid var(--line);
	}
	details {
		border-bottom: 1px solid var(--line);
	}
	summary {
		display: grid;
		grid-template-columns: auto minmax(0, 1fr);
		column-gap: var(--space-3);
		align-items: start;
		max-width: 65ch;
		padding: var(--space-3) 0;
		font-size: var(--text-body);
		line-height: 1.55;
		font-weight: 500;
		cursor: pointer;
		list-style: none;
	}
	summary::-webkit-details-marker {
		display: none;
	}
	summary::before {
		content: '';
		width: 8px;
		height: 8px;
		margin-top: 0.5em;
		border-right: 1.5px solid var(--text-faint);
		border-bottom: 1.5px solid var(--text-faint);
		transform: rotate(45deg);
		transition: transform 0.2s ease;
	}
	details[open] summary::before {
		transform: rotate(-135deg);
	}
	details p {
		margin: 0 0 var(--space-4);
		color: var(--text-muted);
	}
	@media (max-width: 639px) {
		.intro {
			padding: 0 var(--space-4);
		}
		.intro-steps,
		.server-lists {
			grid-template-columns: minmax(0, 1fr);
		}
	}
</style>
