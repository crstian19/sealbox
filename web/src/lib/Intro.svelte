<!-- What sealbox is, below the form: who sees what, then (full mode) the same
     for an agent, and the questions people ask. -->
<script lang="ts">
	import { CopyButton } from '@crstian/aurora-ui'
	import { copyFailedLabel } from '#lib/clipboard.ts'
	import { t } from '#lib/i18n.svelte.ts'
	import type { IntroMode } from '#lib/intro.ts'

	const README = 'https://github.com/crstian19/sealbox#use-with-ai-agents'

	let { mode }: { mode: IntroMode } = $props()

	// What one secret looks like to each side. The readable one is plain words
	// (introSample): a random password would look encrypted already.
	const SEALED = 'q8Zt0fVb2KxWn3Lr7A'
	const SAVED = 'db-password.txt · 24 bytes'

	/** config connects an agent to this very instance, ready to paste. */
	const config = $derived(
		mode === 'full'
			? JSON.stringify(
					{
						mcpServers: {
							sealbox: {
								command: 'sealbox-cli',
								args: [
									'mcp',
									'--server',
									location.origin,
									'--files-dir',
									'/path/to/private-folder',
								],
							},
						},
					},
					null,
					2,
				)
			: '',
	)
</script>

{#if mode !== 'off'}
	<section class="intro" aria-labelledby="intro-who">
		<h2 id="intro-who">{t('introWhoTitle')}</h2>
		<ol class="sides">
			<li>
				<h3>{t('introYou')}</h3>
				<div class="sees">{t('introSample')}</div>
				<p>{t('introYouText')}</p>
			</li>
			<li class="server">
				<h3>{t('introServer')}</h3>
				<div class="sees sealed mono">{SEALED}</div>
				<p>{t('introServerText')}</p>
			</li>
			<li>
				<h3>{t('introReader')}</h3>
				<div class="sees">{t('introSample')}</div>
				<p>{t('introReaderText')}</p>
			</li>
		</ol>

		{#if mode === 'full'}
			<div class="agent" id="agents">
				<div class="pitch">
					<h2>{t('introAgentTitle')}</h2>
					<p>{t('introAgentText')}</p>
					<div class="actions">
						<CopyButton
							value={config}
							showValue={false}
							label={t('introAgentCopy')}
							copiedLabel={t('copied')}
							failedLabel={copyFailedLabel()}
						/>
						<a href={README} rel="noopener noreferrer">{t('introAgentLink')}</a>
					</div>
				</div>
				<ol class="talk" aria-label={t('introAgentExample')}>
					<li class="ask">{t('introAgentAsk')}</li>
					<li>
						<code>create_request</code><span>{t('introAgentStep1')}</span>
					</li>
					<li><code>save_answer</code><span>{t('introAgentStep2')}</span></li>
					<li class="result">
						<span>{t('introAgentSees')}</span>
						<span class="sees sealed mono">{SAVED}</span>
					</li>
				</ol>
			</div>

			<div class="questions">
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
						<a
							href="https://github.com/crstian19/sealbox"
							rel="noopener noreferrer"
						>
							{t('introA4Link')}
						</a>
					</p>
				</details>
			</div>
		{/if}
	</section>
{/if}

<style>
	.intro {
		display: grid;
		grid-template-columns: minmax(0, 1fr);
		gap: var(--space-5);
		width: 100%;
		min-width: 0;
		padding: var(--space-6);
		border: 1px solid var(--line);
		border-radius: var(--radius);
		background: var(--surface);
	}
	h2 {
		font-size: var(--text-title);
		line-height: 1.3;
		font-weight: 600;
		letter-spacing: -0.015em;
		text-wrap: balance;
	}
	h3 {
		font-size: var(--text-body);
		line-height: 1.4;
		font-weight: 600;
	}
	p {
		max-width: 65ch;
		font-size: var(--text-body);
		line-height: 1.55;
		color: var(--text-muted);
		text-wrap: pretty;
	}
	ol {
		margin: 0;
		padding: 0;
		list-style: none;
	}

	/* The middle column is the server: sunken, and it holds no readable text. */
	.sides {
		display: grid;
		grid-template-columns: repeat(3, minmax(0, 1fr));
	}
	.sides li {
		display: grid;
		align-content: start;
		gap: var(--space-3);
		min-width: 0;
		padding: var(--space-5);
	}
	.sides li:first-child {
		padding-inline-start: 0;
	}
	.sides li:last-child {
		padding-inline-end: 0;
	}
	.server {
		border-radius: var(--radius-sm);
		background: var(--surface-sunken);
	}
	.sees {
		display: block;
		min-width: 0;
		padding: var(--space-3) var(--space-4);
		overflow: hidden;
		border: 1px solid var(--line-strong);
		border-radius: var(--radius-sm);
		font-size: var(--text-body);
		line-height: 1.5;
		text-overflow: ellipsis;
		white-space: nowrap;
	}
	.sealed {
		border-style: dashed;
		color: var(--brand-text);
	}

	.agent {
		display: grid;
		grid-template-columns: minmax(0, 1fr) minmax(0, 1fr);
		gap: var(--space-8);
		align-items: center;
		padding-top: var(--space-6);
		border-top: 1px solid var(--line);
		scroll-margin-top: var(--space-6);
	}
	.pitch {
		display: grid;
		gap: var(--space-3);
		min-width: 0;
	}
	.actions {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: var(--space-3) var(--space-5);
		margin-top: var(--space-2);
	}
	.actions a {
		display: inline-flex;
		align-items: center;
		min-height: 2.75rem;
		font-weight: 500;
	}
	.talk {
		display: grid;
		gap: var(--space-3);
		min-width: 0;
		padding: var(--space-5);
		border-radius: var(--radius-sm);
		background: var(--surface-sunken);
		font-size: var(--text-body);
		line-height: 1.5;
	}
	.talk li {
		display: grid;
		grid-template-columns: 9.5rem minmax(0, 1fr);
		gap: var(--space-1) var(--space-3);
		align-items: baseline;
		color: var(--text-muted);
	}
	.talk code {
		font-family: var(--font-mono);
		font-size: var(--text-mono);
		color: var(--text);
	}
	.talk .ask {
		display: block;
		font-weight: 500;
		color: var(--text);
	}
	.talk .result {
		align-items: center;
		padding-top: var(--space-3);
		border-top: 1px solid var(--line);
		font-weight: 500;
		color: var(--text);
	}

	.questions {
		columns: 2;
		column-gap: var(--space-10);
		padding-top: var(--space-2);
		border-top: 1px solid var(--line);
	}
	details {
		break-inside: avoid;
		border-bottom: 1px solid var(--line);
	}
	summary {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: var(--space-4);
		padding: var(--space-4) 0;
		font-size: var(--text-body);
		line-height: 1.4;
		font-weight: 500;
		list-style: none;
		cursor: pointer;
	}
	summary::-webkit-details-marker {
		display: none;
	}
	summary::after {
		content: '';
		flex: none;
		width: 8px;
		height: 8px;
		margin-inline-end: 4px;
		border: solid var(--text-muted);
		border-width: 0 1.5px 1.5px 0;
		transform: translateY(-2px) rotate(45deg);
		transition: transform 0.18s ease-out;
	}
	details[open] summary::after {
		transform: translateY(2px) rotate(225deg);
	}
	details p {
		padding-bottom: var(--space-4);
	}
	@media (prefers-reduced-motion: reduce) {
		summary::after {
			transition: none;
		}
	}

	/* Narrow halves: the file name needs the whole row. */
	@media (max-width: 1079px) {
		.talk .result {
			grid-template-columns: minmax(0, 1fr);
		}
	}
	@media (max-width: 799px) {
		.sides,
		.agent {
			grid-template-columns: minmax(0, 1fr);
		}
		.sides li,
		.sides li:first-child,
		.sides li:last-child {
			padding: var(--space-4) 0;
		}
		.sides .server {
			padding-inline: var(--space-4);
		}
		.agent {
			gap: var(--space-5);
		}
		.questions {
			columns: 1;
		}
	}
	/* Phones: full width like the form's card. */
	@media (max-width: 639px) {
		.intro {
			padding: var(--space-5) var(--space-4);
			border-inline: 0;
			border-radius: 0;
		}
		.talk {
			padding: var(--space-4);
		}
		.talk li {
			grid-template-columns: minmax(0, 1fr);
		}
	}
</style>
