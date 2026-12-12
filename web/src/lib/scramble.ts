// The reveal wave behind ScrambleText.svelte, with no DOM: which characters
// cycle, what they show, the progress at which each one settles, and the
// playback that hands out that progress. ScrambleText turns each progress into
// glyphs and writes them into one text node; the plain text of the page is
// never touched here.
//
// The rules the tests hold: the last frame is the text itself, whitespace is
// never scrambled, only the first ANIMATED_LIMIT characters take part, and the
// same seed answers the same glyphs.

/**
 * GLYPHS is the alphabet a scrambling character cycles through: hex, digits
 * and a few signs, every one of them a single column in the monospace face the
 * revealed text uses, so the width of the block never changes.
 */
export const GLYPHS = '0123456789abcdefABCDEF~!@#$%^&*()+=_'

/**
 * ANIMATED_LIMIT is how many characters from the start of the text take part:
 * the rest is shown at once, so however long the secret is, one frame never
 * walks more than this.
 */
export const ANIMATED_LIMIT = 2000

/** DURATION_MS is the whole wave, short or long text alike. */
export const DURATION_MS = 850

/**
 * SWEEP is the share of the progress the left-to-right sweep covers; the rest
 * is the moment the last characters have settled, which keeps the wave from
 * ending on a hard stop.
 */
const SWEEP = 0.85

/** STAGGER is how much of one character's step the jitter may use: enough to
 * keep neighbours from settling in a straight line, not enough to reorder
 * them. */
const STAGGER = 0.9

/** WHITESPACE is what never scrambles: the layout of the block is the plain
 * text's from the first frame. */
const WHITESPACE = /\s/

/** random is a source of numbers in [0, 1). */
export type Random = () => number

/**
 * seededRandom is a small generator (mulberry32) seeded with an integer: the
 * same seed answers the same sequence, which is what makes a wave reproducible
 * in the tests.
 */
export function seededRandom(seed: number): Random {
	let state = seed >>> 0
	return () => {
		state = (state + 0x6d2b79f5) >>> 0
		let t = Math.imul(state ^ (state >>> 15), 1 | state)
		t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t
		return ((t ^ (t >>> 14)) >>> 0) / 4294967296
	}
}

/**
 * frameAt is the text as it looks after `progress` of the wave, from 0 (every
 * character still cycling) to 1 (the text itself). Whitespace and everything
 * past ANIMATED_LIMIT are always the text's own; a cycling character shows a
 * glyph drawn from `random`, so calling it again with the same generator
 * answers the same frame.
 *
 * A character settles once and stays: the sweep is left to right, and the
 * jitter only moves a character inside its own step, so the order holds.
 */
export function frameAt(
	text: string,
	progress: number,
	random: Random,
): string {
	const at = Number.isFinite(progress) ? Math.min(1, Math.max(0, progress)) : 1
	if (at >= 1) return text
	const end = animatedEnd(text)
	const head = text.slice(0, end)
	const total = scrambling(head)
	let rank = 0
	/** position counts code points, so an emoji stays one character. */
	let position = 0
	let out = ''
	for (const character of head) {
		if (WHITESPACE.test(character)) {
			out += character
			position++
			continue
		}
		const settle =
			((rank + stableJitter(position) * STAGGER) / Math.max(total, 1)) * SWEEP
		out += at >= settle ? character : glyph(random)
		rank++
		position++
	}
	return out + text.slice(end)
}

/**
 * animatedEnd is where the animated part of `text` stops. It never splits a
 * surrogate pair, so the rest of the text is still whole when it is appended.
 */
function animatedEnd(text: string): number {
	if (text.length <= ANIMATED_LIMIT) return text.length
	const second = text.charCodeAt(ANIMATED_LIMIT)
	const splitPair = second >= 0xdc00 && second <= 0xdfff
	return splitPair ? ANIMATED_LIMIT + 1 : ANIMATED_LIMIT
}

/** scrambling counts the characters of a slice that take part in the wave. */
function scrambling(head: string): number {
	let count = 0
	for (const character of head) {
		if (!WHITESPACE.test(character)) count++
	}
	return count
}

/**
 * stableJitter is the share of its step a character uses on its own: a hash of
 * its position, so it is the same on every frame and the wave does not shuffle
 * itself while it runs.
 */
function stableJitter(position: number): number {
	let hash = (position | 0) ^ 0x9e3779b9
	hash = Math.imul(hash ^ (hash >>> 16), 0x85ebca6b)
	hash = Math.imul(hash ^ (hash >>> 13), 0xc2b2ae35)
	return ((hash ^ (hash >>> 16)) >>> 0) / 4294967296
}

/** glyph draws one character of GLYPHS. */
function glyph(random: Random): string {
	const draw = random()
	const index = Number.isFinite(draw)
		? Math.min(GLYPHS.length - 1, Math.max(0, Math.floor(draw * GLYPHS.length)))
		: 0
	return GLYPHS.charAt(index)
}

/**
 * Sink receives what the wave paints: the progress of one frame per step, and
 * one done when the plain text is all that is left (the page already shows it,
 * so done is the layer taking itself away). The frame itself is the caller's:
 * frameAt turns a progress into glyphs.
 */
export interface Sink {
	frame(progress: number): void
	done(): void
}

/** Clock is the scheduling surface a wave runs on: a test drives its own. */
export interface Clock {
	now(): number
	request(callback: (time: number) => void): number
	cancel(handle: number): void
}

/** Wave is a playback in flight: stop cancels the frame it has scheduled. */
export interface Wave {
	stop(): void
}

/** WaveOptions tunes a playback; the zero value is the reveal page's. */
export interface WaveOptions {
	/** reduce is the reader asking for less motion: the text at once. */
	reduce?: boolean
	/** durationMs is the whole wave; DURATION_MS unless a test says otherwise. */
	durationMs?: number
	/** clock schedules the frames; requestAnimationFrame unless a test says so. */
	clock?: Clock
}

/** BROWSER is the clock a page runs on. */
const BROWSER: Clock = {
	now: () => performance.now(),
	request: (callback) => requestAnimationFrame(callback),
	cancel: (handle) => cancelAnimationFrame(handle),
}

/**
 * wave drives the reveal: the opening frame at once, then one frame per
 * animation frame until the progress reaches 1, and done. Reduced motion or a
 * zero duration answers done with no frame at all, so nothing is ever
 * scheduled.
 *
 * The playback holds at most one scheduled handle, and stop cancels it: a
 * component that unmounts mid-wave leaves no frame behind.
 */
export function wave(sink: Sink, options: WaveOptions = {}): Wave {
	const clock = options.clock ?? BROWSER
	const duration = options.durationMs ?? DURATION_MS
	if (options.reduce === true || !(duration > 0)) {
		sink.done()
		return { stop() {} }
	}
	let handle = 0
	let stopped = false
	const start = clock.now()

	/** step paints one frame and schedules the next, or ends the wave. */
	const step = (now: number): void => {
		handle = 0
		if (stopped) return
		const elapsed = Number.isFinite(now) ? now - start : duration
		const progress = Math.min(1, Math.max(0, elapsed / duration))
		if (progress >= 1) {
			sink.done()
			return
		}
		sink.frame(progress)
		handle = clock.request(step)
	}

	sink.frame(0)
	handle = clock.request(step)
	return {
		stop(): void {
			stopped = true
			if (handle !== 0) clock.cancel(handle)
			handle = 0
		},
	}
}

/**
 * reducedMotion answers whether the reader asked for less motion. A server
 * render has no media queries and answers false; a page asks once, when the
 * text is revealed.
 */
export function reducedMotion(): boolean {
	if (typeof window === 'undefined') return false
	return window.matchMedia('(prefers-reduced-motion: reduce)').matches
}
