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
	focusRetry = false,
}: {
	/** Idle label, and the fallback for the other three phases. */
	label: string
	/** Accessible name override for rows that need context (two identical
	 * visible labels must not announce identically). aurora's ActionButton
	 * names itself with the visible label and takes no aria-label prop yet,
	 * so the name is set on the rendered key once it is in the DOM. */
	ariaLabel?: string
	/** id of an element describing the key (a keyboard-shortcut hint, a
	 * context note), set as aria-describedby on the rendered key the same
	 * way: aurora's ActionButton takes no description prop yet. */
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
	// biome-ignore lint/suspicious/noConfusingVoidType: it mirrors aurora's own onrun type, where a returning handler resolves void.
	onrun?: () => boolean | void | Promise<boolean | void>
	/** `primary` fills the key with the accent: one per page, the main action. */
	variant?: 'default' | 'primary'
	/** Takes no pointer, touch or keyboard input and dims the key. */
	disabled?: boolean
	/** Moves focus to the retry key once a failed run shows it. */
	focusRetry?: boolean
} = $props()

let root = $state<HTMLElement>()

/** focusRetryKey waits until the retry key has rendered, then focuses it so a
 * keyboard user does not fall back to the top of the page after a failure. */
function focusRetryKey(): void {
	const deadline = performance.now() + 1000
	const step = () => {
		const button = root?.querySelector<HTMLButtonElement>('button.key.retry')
		if (button && !button.disabled) {
			button.focus()
			return
		}
		if (performance.now() < deadline) requestAnimationFrame(step)
	}
	requestAnimationFrame(step)
}

function onphase(phase: string): void {
	if (phase === 'failed' && focusRetry) focusRetryKey()
}

// biome-ignore lint/style/noRestrictedGlobals: aurora's ActionButton names itself with the visible label and takes no aria props; the contextual name and description are set on the rendered key once the DOM has it.
$effect(() => {
	if (!ariaLabel && !ariaDescribedBy) return
	const button = root?.querySelector('button')
	if (!button) return
	if (ariaLabel) button.setAttribute('aria-label', ariaLabel)
	if (ariaDescribedBy) button.setAttribute('aria-describedby', ariaDescribedBy)
})
</script>

{#if ariaLabel || ariaDescribedBy || focusRetry}
	<!-- display:contents keeps the key a direct flex/grid item exactly as the
	     unwrapped key is. -->
	<span bind:this={root} style="display: contents">
		<ActionButton
			{label}
			savingLabel={savingLabel ?? label}
			savedLabel={savedLabel ?? label}
			failedLabel={failedLabel ?? label}
			retryLabel={retryLabel ?? label}
			{icon}
			{onrun}
			{variant}
			{disabled}
			onchange={onphase}
		/>
	</span>
{:else}
	<ActionButton
		{label}
		savingLabel={savingLabel ?? label}
		savedLabel={savedLabel ?? label}
		failedLabel={failedLabel ?? label}
		retryLabel={retryLabel ?? label}
		{icon}
		{onrun}
		{variant}
		{disabled}
		onchange={onphase}
	/>
{/if}
