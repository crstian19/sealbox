<!-- One aurora ActionButton with the sealbox strings. An action that leaves the
     page (sign in, sign out, copy, download) keeps the same label through every
     phase, so aurora's demo words never surface; an action that stays can pass
     its own saving, saved and failed labels. -->
<script lang="ts">
import { ActionButton } from '@crstian/aurora-ui'

let {
	label,
	savingLabel,
	savedLabel,
	failedLabel,
	retryLabel,
	onrun,
}: {
	/** Idle label, and the fallback for the other three phases. */
	label: string
	savingLabel?: string
	savedLabel?: string
	failedLabel?: string
	retryLabel?: string
	/** Runs the action; resolve false to show the failure. */
	// biome-ignore lint/suspicious/noConfusingVoidType: it mirrors aurora's own onrun type, where a returning handler resolves void.
	onrun?: () => boolean | void | Promise<boolean | void>
} = $props()

// aurora 0.0.3 draws a Retry key after a failure, but its click cannot start
// the action again (the press handler only accepts idle or saved). A failed run
// remounts the key instead, so it comes back ready to be pressed and the page's
// own error message explains what happened.
let attempt = $state(0)

// biome-ignore lint/suspicious/noConfusingVoidType: a handler may resolve nothing, like aurora's onrun.
async function run(): Promise<boolean | void> {
	try {
		const result = await onrun?.()
		if (result === false) {
			attempt += 1
			return false
		}
		return result
	} catch {
		attempt += 1
		return false
	}
}
</script>

{#key attempt}
	<ActionButton
		{label}
		savingLabel={savingLabel ?? label}
		savedLabel={savedLabel ?? label}
		failedLabel={failedLabel ?? label}
		retryLabel={retryLabel ?? label}
		onrun={run}
	/>
{/key}
