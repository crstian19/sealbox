// The dot field's maths: the tests encode what the page promises (a smooth
// disc, a lean that never exceeds a few pixels, a tint that ends exactly at the
// radius) and prove it for every input, not only the ones the screenshots show.

import * as fc from 'fast-check'
import { describe, expect, it } from 'vite-plus/test'
import { capPixelRatio, falloff, mixRgb, pull, rgba, tint } from './dotfield'

describe('falloff', () => {
	it('is full at the pointer and zero at the radius', () => {
		expect(falloff(0, 140)).toBe(1)
		expect(falloff(140, 140)).toBe(0)
		expect(falloff(200, 140)).toBe(0)
		expect(falloff(70, 140)).toBeCloseTo(0.5, 10)
		expect(falloff(139, 140)).toBeLessThan(0.01)
	})

	it('never falls outside 0..1 and never grows with distance', async () => {
		await fc.assert(
			fc.property(
				fc.double({ min: 0, max: 400, noNaN: true }),
				fc.double({ min: 0, max: 400, noNaN: true }),
				fc.double({ min: 0.1, max: 400, noNaN: true }),
				(a, b, radius) => {
					const near = falloff(Math.min(a, b), radius)
					const far = falloff(Math.max(a, b), radius)
					expect(near).toBeGreaterThanOrEqual(far)
					expect(near).toBeLessThanOrEqual(1)
					expect(far).toBeGreaterThanOrEqual(0)
				},
			),
		)
	})

	it('reaches exactly zero at the radius, for any radius', async () => {
		await fc.assert(
			fc.property(fc.double({ min: 0.1, max: 2000, noNaN: true }), (radius) => {
				expect(falloff(radius, radius)).toBe(0)
				expect(falloff(radius * 1.5, radius)).toBe(0)
			}),
		)
	})

	it('is zero for a radius that makes no sense', () => {
		expect(falloff(0, 0)).toBe(0)
		expect(falloff(5, -10)).toBe(0)
	})
})

describe('pull', () => {
	it('leans away from the pointer, never past the maximum', () => {
		// A dot ten pixels to the right of the pointer moves right.
		const right = pull(10, 0, 140, 6)
		expect(right.x).toBeGreaterThan(0)
		expect(right.y).toBeCloseTo(0, 6)
		// Straight above it moves up.
		const up = pull(0, -10, 140, 6)
		expect(up.y).toBeLessThan(0)
		expect(up.x).toBeCloseTo(0, 6)
	})

	it('is zero at the radius, beyond it, and for a dot exactly under it', () => {
		expect(pull(140, 0, 140, 6)).toEqual({ x: 0, y: 0 })
		expect(pull(0, 400, 140, 6)).toEqual({ x: 0, y: 0 })
		expect(pull(0, 0, 140, 6)).toEqual({ x: 0, y: 0 })
	})

	it('returns zero displacement when the grid must stay still', async () => {
		await fc.assert(
			fc.property(
				fc.double({ min: -400, max: 400, noNaN: true }),
				fc.double({ min: -400, max: 400, noNaN: true }),
				(dx, dy) => {
					expect(pull(dx, dy, 140, 6, false)).toEqual({ x: 0, y: 0 })
				},
			),
		)
	})

	it('never moves a dot further than the maximum, for any pointer', async () => {
		await fc.assert(
			fc.property(
				fc.double({ min: -2000, max: 2000, noNaN: true }),
				fc.double({ min: -2000, max: 2000, noNaN: true }),
				fc.double({ min: 1, max: 400, noNaN: true }),
				fc.double({ min: 0, max: 20, noNaN: true }),
				(dx, dy, radius, max) => {
					const offset = pull(dx, dy, radius, max)
					expect(Math.hypot(offset.x, offset.y)).toBeLessThanOrEqual(max + 1e-9)
					// The lean points the way the dot leaves the pointer.
					expect(offset.x * dx).toBeGreaterThanOrEqual(0)
					expect(offset.y * dy).toBeGreaterThanOrEqual(0)
				},
			),
		)
	})
})

describe('tint', () => {
	it('is nothing outside the disc and strongest at the pointer', () => {
		expect(tint(140, 140, 0.6)).toBe(0)
		expect(tint(400, 140, 0.6)).toBe(0)
		expect(tint(0, 140, 0.6)).toBeCloseTo(0.6, 10)
	})

	it('stays inside 0..max', async () => {
		await fc.assert(
			fc.property(
				fc.double({ min: 0, max: 2000, noNaN: true }),
				fc.double({ min: 0, max: 300, noNaN: true }),
				(distance, radius) => {
					const weight = tint(distance, radius, 0.6)
					expect(weight).toBeGreaterThanOrEqual(0)
					expect(weight).toBeLessThanOrEqual(0.6)
				},
			),
		)
	})
})

describe('capPixelRatio', () => {
	it('caps a dense screen and keeps a normal one', () => {
		expect(capPixelRatio(1)).toBe(1)
		expect(capPixelRatio(1.5)).toBe(1.5)
		expect(capPixelRatio(2)).toBe(2)
		expect(capPixelRatio(3)).toBe(2)
		expect(capPixelRatio(3, 1.5)).toBe(1.5)
	})

	it('falls back to one pixel per CSS pixel for a broken ratio', () => {
		expect(capPixelRatio(0)).toBe(1)
		expect(capPixelRatio(-2)).toBe(1)
		expect(capPixelRatio(Number.NaN)).toBe(1)
		expect(capPixelRatio(Number.POSITIVE_INFINITY)).toBe(1)
	})
})

describe('mixRgb', () => {
	const base = { r: 20, g: 40, b: 60 }
	const primary = { r: 120, g: 140, b: 160 }

	it('returns the endpoints exactly and clamps the rest', () => {
		expect(mixRgb(base, primary, 0)).toEqual(base)
		expect(mixRgb(base, primary, 1)).toEqual(primary)
		expect(mixRgb(base, primary, -1)).toEqual(base)
		expect(mixRgb(base, primary, 2)).toEqual(primary)
		expect(mixRgb(base, primary, 0.5)).toEqual({ r: 70, g: 90, b: 110 })
	})

	it('stays between the two colours for any weight', async () => {
		await fc.assert(
			fc.property(fc.double({ min: 0, max: 1, noNaN: true }), (t) => {
				const mixed = mixRgb(base, primary, t)
				expect(mixed.r).toBeGreaterThanOrEqual(base.r)
				expect(mixed.r).toBeLessThanOrEqual(primary.r)
				expect(mixed.b).toBeGreaterThanOrEqual(base.b)
				expect(mixed.b).toBeLessThanOrEqual(primary.b)
			}),
		)
	})
})

describe('rgba', () => {
	it('writes the canvas fill style', () => {
		expect(rgba({ r: 10, g: 20, b: 30 }, 0.16)).toBe('rgba(10, 20, 30, 0.16)')
		// Alpha is clamped, so a stray weight can never paint an opaque dot.
		expect(rgba({ r: 0, g: 0, b: 0 }, 4)).toBe('rgba(0, 0, 0, 1)')
		expect(rgba({ r: 0, g: 0, b: 0 }, -1)).toBe('rgba(0, 0, 0, 0)')
	})
})
