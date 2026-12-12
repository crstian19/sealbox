<script lang="ts">
/**
 * ScrambleText is the animated layer of a revealed text: for under a second its
 * characters cycle through glyphs and settle left to right, then the layer goes
 * away.
 *
 * The plain text is not this component's: the page renders it in its own
 * element, which owns the box, the selection and the screen reader. This layer
 * is aria-hidden, takes no pointer events, cannot be selected, and covers the
 * plain text with the same background, so what a copy, a download or a reader
 * gets is the real text from the first frame.
 *
 * One text node, updated per animation frame: nothing is injected as markup and
 * nothing is added per character.
 */
import { onMount } from 'svelte'
import {
	frameAt,
	reducedMotion,
	seededRandom,
	type Wave,
	wave,
} from '#lib/scramble.ts'

let { text }: { text: string } = $props()

/** seed picks which glyphs show. It is decoration, not a secret. */
const seed = Math.floor(Math.random() * 0x1_0000_0000)

/** reduce is the reader's answer at the moment the text is revealed. */
const reduce = reducedMotion()

/** progress is how far the wave has come, or null when there is no layer: the
 * empty text, reduced motion, and the moment the wave ends. */
let progress = $state<number | null>(reduce ? null : 0)

/** frame is what the layer shows: a function of the text, the progress and the
 * seed, so every frame is a frame of the same wave. */
const frame = $derived(
	progress === null || text === ''
		? null
		: frameAt(
				text,
				progress,
				seededRandom(seed + Math.round(progress * 1_000_000)),
			),
)

onMount(() => {
	if (text === '') return
	const playback: Wave = wave(
		{
			frame: (value) => {
				progress = value
			},
			done: () => {
				progress = null
			},
		},
		{ reduce },
	)
	return () => playback.stop()
})
</script>

{#if frame !== null}
	<div class="layer" data-testid="scramble" aria-hidden="true">
		<pre class="mono glyphs">{frame}</pre>
	</div>
{/if}

<style>
	/* The cover sits on the page's own text box, drawn from the padding box of
	 * the element that holds both layers, and repaints it in the same colour so
	 * the letters underneath never show through the glyphs. */
	.layer {
		position: absolute;
		top: 0;
		left: 0;
		right: 0;
		z-index: 1;
		padding: inherit;
		border-radius: inherit;
		background-color: inherit;
		pointer-events: none;
		user-select: none;
	}
	/* The glyphs keep the box they cover: same mono face (the global .mono the
	 * plain text uses), same wrapping, same tab stops, inherited from the element
	 * that holds both layers. The colour is the text colour where a character
	 * settles, shading into the theme accent at the cycling end; the accent is
	 * mixed with the text colour so a glyph stays readable on the box. */
	.glyphs {
		margin: 0;
		padding: 0;
		white-space: inherit;
		tab-size: inherit;
		background-image: linear-gradient(
			90deg,
			var(--text) 0%,
			color-mix(in oklch, var(--brand) 72%, var(--text)) 55%,
			var(--brand) 100%
		);
		background-clip: text;
		-webkit-background-clip: text;
		color: transparent;
	}
</style>
