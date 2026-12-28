<!-- One aurora ActionButton with the sealbox strings. An action that leaves the
     page (sign in, sign out, copy, download) keeps the same label through every
     phase, so aurora's demo words never surface; an action that stays can pass
     its own saving, saved and failed labels. -->
<script lang="ts">
	import { ActionButton } from '@crstian/aurora-ui'
	import type { Snippet } from 'svelte'

	let {
		label,
		ariaLabel,
		ariaDescribedBy,
		savingLabel,
		savedLabel,
		failedLabel,
		retryLabel,
		icon,
		onrun,
		variant = 'default',
		disabled = false,
	}: {
		/** Idle label, and the fallback for the other three phases. */
		label: string
		/** Accessible name for rows that need context: two identical visible labels
		 * must not announce identically. */
		ariaLabel?: string
		/** id of an element describing the key, such as a shortcut hint. */
		ariaDescribedBy?: string
		savingLabel?: string
		savedLabel?: string
		/** One or two words: the key cannot wrap and the retry key sits beside it,
		 * so the explanation goes in an alert, never here. */
		failedLabel?: string
		retryLabel?: string
		/** Idle icon in place of aurora's upload arrow; the spinner, check and
		 * alert stay. */
		icon?: Snippet
		/** Runs the action; resolve false to show the failure and the retry. */
		// `void` on purpose: it mirrors aurora's own onrun type, where a returning handler resolves void.
		onrun?: () => boolean | void | Promise<boolean | void>
		/** `primary` fills the key with the accent: one per page, the main action. */
		variant?: 'default' | 'primary'
		/** Takes no pointer, touch or keyboard input and dims the key. */
		disabled?: boolean
	} = $props()

	/** RESET_MS is how long a key shows that it worked before it is ready again: a
	 * key that stays on its check looks used up. A failure stays until it is read. */
	const RESET_MS = 1500
</script>

<ActionButton
	{label}
	{ariaLabel}
	{ariaDescribedBy}
	savingLabel={savingLabel ?? label}
	savedLabel={savedLabel ?? label}
	failedLabel={failedLabel ?? label}
	retryLabel={retryLabel ?? label}
	{icon}
	{onrun}
	{variant}
	{disabled}
	resetAfter={RESET_MS}
/>
