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
	variant = 'default',
	disabled = false,
}: {
	/** Idle label, and the fallback for the other three phases. */
	label: string
	savingLabel?: string
	savedLabel?: string
	failedLabel?: string
	retryLabel?: string
	/** Runs the action; resolve false to show the failure and the retry. */
	// biome-ignore lint/suspicious/noConfusingVoidType: it mirrors aurora's own onrun type, where a returning handler resolves void.
	onrun?: () => boolean | void | Promise<boolean | void>
	/** `primary` fills the key with the accent: one per page, the main action. */
	variant?: 'default' | 'primary'
	/** Takes no pointer, touch or keyboard input and dims the key. */
	disabled?: boolean
} = $props()
</script>

<ActionButton
	{label}
	savingLabel={savingLabel ?? label}
	savedLabel={savedLabel ?? label}
	failedLabel={failedLabel ?? label}
	retryLabel={retryLabel ?? label}
	{onrun}
	{variant}
	{disabled}
/>
