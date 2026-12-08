<!-- Sign-in card: used on the create page when auth is on but the user is not logged in. -->
<script lang="ts">
import { ActionButton } from '@crstian/aurora-ui'
import { signIn } from '#lib/auth.svelte.ts'
import { t } from '#lib/i18n.svelte.ts'

let { authMode }: { authMode: string } = $props()

/** onrun hands the browser to the identity provider: the promise never
 * resolves, so the key keeps its spinner until the page is replaced. */
function onrun(): Promise<void> {
	signIn('/')
	return new Promise(() => {})
}

const label = $derived(
	authMode === 'github' ? t('signInGitHub') : t('signInButton'),
)
</script>

<section class="card flow appear" aria-labelledby="sign-in-title">
	<div>
		<h1 id="sign-in-title">{t('signInTitle')}</h1>
		<p class="lead">{t('signInLead')}</p>
	</div>

	<div class="key-row key-primary">
		<ActionButton {label} savingLabel={t('signingIn')} savedLabel={label} failedLabel={t('signInButton')} {onrun} />
	</div>
</section>
