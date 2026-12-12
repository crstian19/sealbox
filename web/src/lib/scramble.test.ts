// The reveal wave's rules, held for every input: the last frame is the text
// itself, whitespace never scrambles, a character settles once and the order
// is left to right, only the first ANIMATED_LIMIT characters take part, the
// same seed paints the same wave, and a playback schedules nothing when the
// reader asked for less motion and cancels its frame when it is stopped.

import fc from 'fast-check'
import { describe, expect, it } from 'vitest'
import {
	ANIMATED_LIMIT,
	type Clock,
	DURATION_MS,
	frameAt,
	GLYPHS,
	reducedMotion,
	type Sink,
	seededRandom,
	wave,
} from './scramble'

/** sample is a text with a little of everything the wave has to leave alone. */
const SAMPLE =
	'postgres://admin:Hk7!vR2#pLq9@db.internal:5432\n\tline two\r\nline three  '

/** glyphsOnly says whether every character is a glyph or whitespace. */
function glyphsOnly(frame: string): boolean {
	return Array.from(frame).every(
		(character) => GLYPHS.includes(character) || /\s/.test(character),
	)
}

/** whitespaceOf returns the whitespace of a text, position by position. */
function whitespaceOf(text: string): { at: number; character: string }[] {
	return Array.from(text).flatMap((character, at) =>
		/\s/.test(character) ? [{ at, character }] : [],
	)
}

describe('frameAt', () => {
	it('answers the text itself at the end of the wave', () => {
		const random = seededRandom(1)
		expect(frameAt(SAMPLE, 1, random)).toBe(SAMPLE)
		// Beyond the end and with a progress that makes no sense, the same.
		expect(frameAt(SAMPLE, 2, random)).toBe(SAMPLE)
		expect(frameAt(SAMPLE, Number.NaN, random)).toBe(SAMPLE)
		// Before the start it is the opening frame, not an error.
		expect(frameAt('secret', -1, seededRandom(2))).not.toBe('secret')
	})

	it('scrambles every character that is not whitespace at the start', () => {
		const frame = frameAt(SAMPLE, 0, seededRandom(3))
		expect(Array.from(frame)).toHaveLength(Array.from(SAMPLE).length)
		expect(glyphsOnly(frame)).toBe(true)
		// The sample carries no glyph alongside its letters: not one letter is
		// still there at the opening frame, apart from the whitespace.
		for (const [at, character] of Array.from(SAMPLE).entries()) {
			if (/\s/.test(character)) continue
			expect(Array.from(frame)[at]).not.toBe(character)
		}
	})

	it('never touches whitespace and never changes the length', () => {
		fc.assert(
			fc.property(
				fc.string({ minLength: 1, maxLength: 400 }),
				fc.double({ min: 0, max: 1, noNaN: true }),
				fc.integer({ min: 0, max: 1_000_000 }),
				(text, progress, seed) => {
					const frame = frameAt(text, progress, seededRandom(seed))
					expect(Array.from(frame)).toHaveLength(Array.from(text).length)
					const frameCharacters = Array.from(frame)
					for (const { at, character } of whitespaceOf(text)) {
						expect(frameCharacters[at]).toBe(character)
					}
				},
			),
		)
	})

	it('only paints the glyphs and the text', () => {
		fc.assert(
			fc.property(
				fc.string({ maxLength: 200 }),
				fc.double({ max: 1 }),
				(text, progress) => {
					const allowed = new Set([...Array.from(text), ...Array.from(GLYPHS)])
					const frame = frameAt(text, progress, seededRandom(7))
					for (const character of frame) {
						expect(allowed.has(character)).toBe(true)
					}
				},
			),
		)
	})

	it('settles from the left, one character at a time', () => {
		// 'q' is not a glyph, so a settled character is the only way to see a
		// 'q' in the frame: the settled ones must form a prefix.
		const text = 'q'.repeat(120)
		fc.assert(
			fc.property(fc.double({ min: 0, max: 1, noNaN: true }), (progress) => {
				const frame = Array.from(frameAt(text, progress, seededRandom(5)))
				const firstCycling = frame.findIndex((character) => character !== 'q')
				if (firstCycling === -1) return
				expect(
					frame.slice(firstCycling).every((character) => character !== 'q'),
				).toBe(true)
			}),
		)
	})

	it('animates only the start of a long text', () => {
		const text = `${'a'.repeat(ANIMATED_LIMIT)}${'z'.repeat(3000)}`
		const frame = frameAt(text, 0, seededRandom(11))
		expect(Array.from(frame)).toHaveLength(Array.from(text).length)
		// Past the limit the characters are the text's own, from the opening
		// frame on: nothing that far in is ever scrambled.
		expect(frame.slice(ANIMATED_LIMIT)).toBe(text.slice(ANIMATED_LIMIT))
		// The animated part is still cycling.
		expect(frame.slice(0, ANIMATED_LIMIT)).not.toBe('a'.repeat(ANIMATED_LIMIT))
	})

	it('never splits a surrogate pair at the limit', () => {
		// The limit falls between the two halves of the emoji: the pair moves
		// into the animated part whole, and the text after the limit is intact.
		const text = `${'a'.repeat(ANIMATED_LIMIT - 1)}😀${'b'.repeat(10)}`
		const frame = frameAt(text, 0, seededRandom(13))
		expect(Array.from(frame)).toHaveLength(Array.from(text).length)
		expect(frame.slice(-10)).toBe('b'.repeat(10))
		// Every code point of the frame is a whole one: no half of a pair, from
		// the animated part or from the tail.
		expect(glyphsOnly(frame)).toBe(true)
		expect(frameAt(text, 1, seededRandom(13))).toBe(text)
	})

	it('paints the same wave for the same seed', () => {
		const first = frameAt(SAMPLE, 0.4, seededRandom(42))
		expect(frameAt(SAMPLE, 0.4, seededRandom(42))).toBe(first)
		expect(frameAt(SAMPLE, 0.4, seededRandom(43))).not.toBe(first)
	})

	it('keeps an empty text empty', () => {
		expect(frameAt('', 0.3, seededRandom(1))).toBe('')
		expect(frameAt('', 1, seededRandom(1))).toBe('')
	})
})

describe('seededRandom', () => {
	it('answers one sequence per seed, inside [0, 1)', () => {
		const a = seededRandom(9)
		const b = seededRandom(9)
		for (let i = 0; i < 50; i++) {
			const value = a()
			expect(value).toBe(b())
			expect(value).toBeGreaterThanOrEqual(0)
			expect(value).toBeLessThan(1)
		}
		expect(seededRandom(9)()).not.toBe(seededRandom(10)())
	})
})

/** FAKE is a clock a test drives: no timer, no browser. */
function fakeClock(stepMs = 16) {
	let time = 0
	let handle = 0
	const pending = new Map<number, (time: number) => void>()
	const cancelled: number[] = []
	const clock: Clock = {
		now: () => time,
		request(callback) {
			handle += 1
			pending.set(handle, callback)
			return handle
		},
		cancel(scheduled) {
			cancelled.push(scheduled)
			pending.delete(scheduled)
		},
	}
	return {
		clock,
		cancelled,
		/** tick renders one frame, as the browser would. */
		tick(): void {
			time += stepMs
			const due = [...pending.values()]
			pending.clear()
			for (const callback of due) callback(time)
		},
		get scheduled(): number {
			return pending.size
		},
		get time(): number {
			return time
		},
	}
}

/** recorder collects what a playback paints. */
function recorder() {
	const frames: number[] = []
	let done = 0
	const sink: Sink = {
		frame: (progress) => frames.push(progress),
		done: () => {
			done += 1
		},
	}
	return {
		sink,
		frames,
		get done() {
			return done
		},
	}
}

describe('wave', () => {
	it('promises a wave short enough to read', () => {
		expect(DURATION_MS).toBeLessThan(900)
	})

	it('paints an opening frame at once and one per frame', () => {
		const fake = fakeClock()
		const sink = recorder()
		wave(sink.sink, { clock: fake.clock })

		// The opening frame is synchronous: the layer is up before the first
		// paint, and the wave starts from the beginning.
		expect(sink.frames).toEqual([0])
		expect(sink.done).toBe(0)
		expect(fake.scheduled).toBe(1)

		for (let step = 0; step < 5; step++) fake.tick()
		expect(sink.frames.length).toBeGreaterThan(1)
		expect(sink.done).toBe(0)
		// Progress only ever moves forward, and never reaches the end before
		// done says so.
		for (const [at, progress] of sink.frames.entries()) {
			expect(progress).toBeGreaterThanOrEqual(0)
			expect(progress).toBeLessThan(1)
			if (at > 0) expect(progress).toBeGreaterThan(sink.frames[at - 1] ?? 0)
		}
	})

	it('ends on the plain text, once, in the time it promised', () => {
		const fake = fakeClock()
		const sink = recorder()
		wave(sink.sink, { clock: fake.clock })
		let ticks = 0
		for (; ticks < 200 && sink.done === 0; ticks++) fake.tick()

		expect(sink.done).toBe(1)
		expect(fake.scheduled).toBe(0)
		expect(fake.cancelled).toHaveLength(0)
		// The wave is over in the duration, not in the length of the text.
		expect(fake.time).toBeLessThan(DURATION_MS + 32)
		// The last frame painted was short of the end: the text itself is what
		// the page already shows, so done is the layer going away.
		expect(sink.frames.at(-1)).toBeLessThan(1)
	})

	it('schedules nothing with reduced motion', () => {
		const fake = fakeClock()
		const sink = recorder()
		wave(sink.sink, { clock: fake.clock, reduce: true })
		expect(sink.frames).toHaveLength(0)
		expect(sink.done).toBe(1)
		expect(fake.scheduled).toBe(0)
		fake.tick()
		expect(sink.frames).toHaveLength(0)
	})

	it('schedules nothing when there is no time for a wave', () => {
		const fake = fakeClock()
		const sink = recorder()
		wave(sink.sink, { clock: fake.clock, durationMs: 0 })
		expect(sink.frames).toHaveLength(0)
		expect(sink.done).toBe(1)
		expect(fake.scheduled).toBe(0)
	})

	it('cancels its frame on stop and paints nothing more', () => {
		const fake = fakeClock()
		const sink = recorder()
		const playback = wave(sink.sink, { clock: fake.clock })
		fake.tick()
		const painted = sink.frames.length

		playback.stop()
		expect(fake.cancelled).toHaveLength(1)
		expect(fake.scheduled).toBe(0)

		// A frame that was already queued can still run; it must do nothing.
		fake.tick()
		expect(sink.frames).toHaveLength(painted)
		expect(sink.done).toBe(0)
	})

	it('stops painting once it has ended', () => {
		const fake = fakeClock()
		const sink = recorder()
		const playback = wave(sink.sink, { clock: fake.clock })
		for (let step = 0; step < 200 && sink.done === 0; step++) fake.tick()
		const painted = sink.frames.length
		playback.stop()
		fake.tick()
		expect(sink.frames).toHaveLength(painted)
	})
})

describe('reducedMotion', () => {
	it('answers the media query, and nothing on a server', () => {
		const globals = globalThis as { window?: unknown }
		const saved = globals.window
		delete globals.window
		expect(reducedMotion()).toBe(false)
		globals.window = { matchMedia: () => ({ matches: true }) }
		expect(reducedMotion()).toBe(true)
		globals.window = { matchMedia: () => ({ matches: false }) }
		expect(reducedMotion()).toBe(false)
		if (saved === undefined) delete globals.window
		else globals.window = saved
	})
})
