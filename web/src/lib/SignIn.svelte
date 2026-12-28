<!-- Sign-in card: used on the create page when auth is on but the user is not logged in. -->
<script lang="ts">
	import { ActionButton } from '@crstian/aurora-ui'
	import { signIn } from '#lib/auth.svelte.ts'
	import Icon from '#lib/Icon.svelte'
	import { t } from '#lib/i18n.svelte.ts'

	let { authMode, returnTo = '/' }: { authMode: string; returnTo?: string } =
		$props()

	let label = $derived(
		authMode === 'github' ? t('signInGitHub') : t('signInButton'),
	)

	function onClick(): void {
		signIn(returnTo)
	}
</script>

<section class="card flow appear" aria-labelledby="sign-in-title">
	<div>
		<h1 id="sign-in-title">{t('signInTitle')}</h1>
		<p class="lead">{t('signInLead')}</p>
	</div>

	<div class="actions">
		<ActionButton
			{label}
			savingLabel={label}
			savedLabel={label}
			failedLabel={label}
			onrun={onClick}
		>
			{#snippet icon()}<Icon name="shield" />{/snippet}
		</ActionButton>
	</div>
</section>

<style>
	.actions {
		display: flex;
		justify-content: center;
	}
</style>
