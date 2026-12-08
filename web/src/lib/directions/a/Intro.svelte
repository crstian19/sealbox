<script lang="ts">
// Direction A: the left column of the calm layout. What sealbox is, in one
// line, and the three promises that make it safe. It only renders in
// development with ?direction=a, so the shipped page never shows it.
import Icon from '#lib/Icon.svelte'
import { t } from '#lib/i18n.svelte.ts'
</script>

<div class="intro">
	<p class="intro-lead">{t('calmLead')}</p>
	<ul class="trust">
		<li>
			<span class="trust-mark"><Icon name="lock" /></span>
			<span class="trust-text">
				<b>{t('calmBrowser')}</b>
				<span>{t('calmBrowserLead')}</span>
			</span>
		</li>
		<li>
			<span class="trust-mark"><Icon name="shield" /></span>
			<span class="trust-text">
				<b>{t('calmServer')}</b>
				<span>{t('calmServerLead')}</span>
			</span>
		</li>
		<li>
			<span class="trust-mark"><Icon name="trash" /></span>
			<span class="trust-text">
				<b>{t('calmGone')}</b>
				<span>{t('calmGoneLead')}</span>
			</span>
		</li>
	</ul>
</div>

<style>
	.intro {
		display: grid;
		gap: 24px;
	}
	.intro-lead {
		margin: 0;
		max-width: 42ch;
		font-size: 15px;
		line-height: 1.65;
		color: var(--text-muted);
		text-wrap: pretty;
	}
	.trust {
		display: grid;
		gap: 18px;
		margin: 0;
		padding: 0;
		list-style: none;
	}
	.trust li {
		display: flex;
		align-items: flex-start;
		gap: 12px;
	}
	.trust-mark {
		display: grid;
		place-items: center;
		flex: none;
		width: 30px;
		height: 30px;
		border: 1px solid var(--line);
		border-radius: 9px;
		color: var(--brand);
		background: var(--surface);
	}
	.trust-text {
		display: grid;
		gap: 2px;
		font-size: 14px;
		line-height: 1.5;
	}
	.trust-text b {
		font-weight: 600;
		color: var(--text);
	}
	.trust-text span {
		color: var(--text-muted);
		max-width: 34ch;
	}
</style>
