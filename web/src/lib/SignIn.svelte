<!-- Sign-in card: used on the create page when auth is on but the user is not logged in. -->
<script lang="ts">
import { signIn } from '#lib/auth.svelte.ts'
import Icon from '#lib/Icon.svelte'
import { t } from '#lib/i18n.svelte.ts'

let { authMode }: { authMode: string } = $props()

function onClick(): void {
	signIn('/')
}
</script>

<section class="card stack appear" aria-labelledby="sign-in-title">
	<div>
		<h1 id="sign-in-title">{t('signInTitle')}</h1>
		<p class="lead">{t('signInLead')}</p>
	</div>

	<button class="btn btn-primary btn-block" type="button" onclick={onClick}>
		<Icon name="shield" />
		{authMode === 'github' ? t('signInGitHub') : t('signInButton')}
	</button>
</section>