// The maths behind the dot field, with no canvas and no DOM: how far a dot
// leans away from the pointer, how much of the theme primary it takes, and how
// the device pixel ratio is capped. DotField.svelte paints what these answer.

import type { Rgb } from './theme/css-color'

/** DotOffset is how far a dot moved, in CSS pixels, and in which direction. */
export interface DotOffset {
	x: number
	y: number
}

/**
 * falloff is the influence of the pointer at `distance`: 1 at the pointer, and
 * exactly 0 at `radius` or beyond. It is a smoothstep, so the edge of the disc
 * has no visible seam and the value never overshoots.
 */
export function falloff(distance: number, radius: number): number {
	if (!(radius > 0) || !(distance < radius)) return 0
	const t = distance <= 0 ? 1 : 1 - distance / radius
	return t * t * (3 - 2 * t)
}

/**
 * pull is the offset a dot at (dx, dy) from the pointer takes: away from the
 * pointer, at most `max` pixels at its centre. `motion` false is the
 * reduced-motion and coarse-pointer case, where the grid stays still.
 */
export function pull(
	dx: number,
	dy: number,
	radius: number,
	max: number,
	motion = true,
): DotOffset {
	if (!motion) return { x: 0, y: 0 }
	const distance = Math.hypot(dx, dy)
	const strength = falloff(distance, radius)
	// A dot exactly under the pointer has no direction to lean in.
	if (strength === 0 || distance === 0) return { x: 0, y: 0 }
	const scale = (max * strength) / distance
	const x = dx * scale
	const y = dy * scale
	// A dot close enough that the division overflows has no lean a screen can
	// show: every finite input still answers a finite offset.
	return Number.isFinite(x) && Number.isFinite(y) ? { x, y } : { x: 0, y: 0 }
}

/** tint is how much of the theme primary a dot at `distance` takes: 0 outside
 * the radius, `max` at its centre. */
export function tint(distance: number, radius: number, max: number): number {
	return falloff(distance, radius) * max
}

/**
 * capPixelRatio is the canvas backing store ratio: the device ratio, never
 * below 1 and never above `max`, so a 3x screen does not pay for 3x the
 * pixels.
 */
export function capPixelRatio(ratio: number, max = 2): number {
	if (!Number.isFinite(ratio) || ratio <= 0) return 1
	return Math.min(ratio, max)
}

/** mixRgb blends two colours; t is clamped to 0..1 and rounds each channel. */
export function mixRgb(from: Rgb, to: Rgb, t: number): Rgb {
	const k = Math.min(1, Math.max(0, t))
	const channel = (a: number, b: number) => Math.round(a + (b - a) * k)
	return {
		r: channel(from.r, to.r),
		g: channel(from.g, to.g),
		b: channel(from.b, to.b),
	}
}

/** rgba renders a colour with an alpha as a canvas fill style. */
export function rgba({ r, g, b }: Rgb, alpha: number): string {
	const a = Math.min(1, Math.max(0, alpha))
	return `rgba(${Math.round(r)}, ${Math.round(g)}, ${Math.round(b)}, ${a})`
}
