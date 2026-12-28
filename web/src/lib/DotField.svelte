<script lang="ts">
	/**
	 * DotField paints the page ground: a fine grid of small dots in a soft tone of
	 * the base content. Near the pointer the dots lean a few pixels away and take
	 * the theme primary, then ease back; the grid itself never moves outside that
	 * disc. It is decoration: aria-hidden, no pointer events, no text.
	 *
	 * One canvas, fixed to the viewport, below the page and above the page ground.
	 * The loop parks as soon as nothing moves (the pointer has been still for
	 * about a second, or the tab is hidden), so an idle page schedules no frame at
	 * all; the static grid is a single path. Colours come from the theme tokens on
	 * <html>, which the picker writes through the CSSOM, so a MutationObserver on
	 * that element is what repaints on a theme or scheme change.
	 */
	import { onMount } from 'svelte'
	import { capPixelRatio, mixRgb, pull, rgba, tint } from '#lib/dotfield.ts'
	import { parseCssColor, type Rgb } from '#lib/theme/css-color.ts'

	/** Colours are the two theme roles the field paints with, and the alpha of a
	 * dot in the scheme in effect. */
	interface Colours {
		base: Rgb
		primary: Rgb
		alpha: number
	}

	/** Dot is one dot of the grid: where it rests, and where it has leaned to. */
	interface Dot {
		x: number
		y: number
		dx: number
		dy: number
	}

	/** The grid pitch and dot size, in CSS pixels. */
	const SPACING = 24
	const DOT_RADIUS = 1.2
	/** How far the pointer reaches: the disc radius, the lean and the tint. */
	const RADIUS = 180
	const MAX_PULL = 14
	const MAX_TINT = 0.6
	/** Near the pointer a dot becomes clearly visible: its alpha rises towards
	 * NEAR_ALPHA and its radius towards NEAR_SCALE times the resting one, so the
	 * pointer leaves a soft, readable wake in the theme colour. */
	const NEAR_ALPHA = 0.75
	const NEAR_SCALE = 2.2
	/** Dots stay this far behind the text. A dot on a dark ground reads louder at
	 * the same alpha, so the dark palette takes a lighter hand. */
	const BASE_ALPHA = 0.13
	const DARK_ALPHA = 0.075
	/** The loop parks after this long with the pointer still, and leaves a dot
	 * alone once it is within a twentieth of a pixel of where it belongs. */
	const IDLE_MS = 900
	const SETTLE_PX = 0.05
	/** Easing time constant: the dots trail the pointer without smearing behind. */
	const EASE_MS = 110
	const TAU = Math.PI * 2

	/** NEUTRAL is only used if the theme tokens cannot be parsed at all. */
	const NEUTRAL: Rgb = { r: 128, g: 128, b: 132 }

	let canvas = $state<HTMLCanvasElement | null>(null)
	/** active mirrors whether a frame is scheduled: the e2e reads it to prove the
	 * loop parks instead of spinning. */
	let active = $state(false)

	onMount(() => {
		const el = canvas
		const context = el?.getContext('2d')
		if (!el || !context) return
		return startDotField(el, context)
	})

	/**
	 * startDotField paints the grid and owns its loop. It starts on a pointer move
	 * and parks once the pointer has been still, so a page nobody touches schedules
	 * no frame at all; the returned function is the teardown.
	 */
	function startDotField(
		el: HTMLCanvasElement,
		ctx: CanvasRenderingContext2D,
	): () => void {
		const motion = window.matchMedia('(prefers-reduced-motion: reduce)')
		const coarse = window.matchMedia('(hover: none), (pointer: coarse)')
		/** still is the reduced-motion and coarse-pointer case: a static grid. */
		const still = (): boolean => motion.matches || coarse.matches

		let colours = readColours()
		let width = 1
		let height = 1
		/** dots holds the resting centre of every dot and where it has leaned to,
		 * in CSS pixels. */
		let dots: Dot[] = []
		/** The pointer, and the eased point the dots follow. */
		const pointer = { x: 0, y: 0, inside: false }
		let easedX = 0
		let easedY = 0
		let strength = 0
		let lastPointer = 0
		let frame = 0
		let running = false
		let lastFrame = 0

		function readColours(): Colours {
			const style = getComputedStyle(document.documentElement)
			const base =
				parseCssColor(style.getPropertyValue('--color-base-content')) ?? NEUTRAL
			const primary = parseCssColor(style.getPropertyValue('--color-primary'))
			const dark = style.colorScheme.includes('dark')
			return {
				base,
				primary: primary ?? base,
				alpha: dark ? DARK_ALPHA : BASE_ALPHA,
			}
		}

		function resize(): void {
			width = Math.max(1, window.innerWidth)
			height = Math.max(1, window.innerHeight)
			const ratio = capPixelRatio(window.devicePixelRatio)
			el.width = Math.round(width * ratio)
			el.height = Math.round(height * ratio)
			ctx.setTransform(ratio, 0, 0, ratio, 0, 0)
			const cols = Math.ceil(width / SPACING) + 1
			const rows = Math.ceil(height / SPACING) + 1
			dots = []
			for (let row = 0; row < rows; row++) {
				for (let col = 0; col < cols; col++) {
					dots.push({
						x: col * SPACING + SPACING / 2,
						y: row * SPACING + SPACING / 2,
						dx: 0,
						dy: 0,
					})
				}
			}
		}

		/** nearWeight is how much of the primary a dot takes: 0 for every dot out of
		 * the pointer's reach, so a still page paints them all in one path. */
		function nearWeight(dot: Dot): number {
			const weight =
				tint(Math.hypot(dot.x - easedX, dot.y - easedY), RADIUS, MAX_TINT) *
				strength
			return weight > 0.004 ? weight : 0
		}

		/** paint draws the grid: the dots out of reach in one path, then the few the
		 * pointer tints, each in its own colour. */
		function paint(): void {
			ctx.clearRect(0, 0, width, height)
			const { base, primary, alpha } = colours
			ctx.fillStyle = rgba(base, alpha)
			ctx.beginPath()
			for (const dot of dots) {
				if (nearWeight(dot) > 0) continue
				ctx.moveTo(dot.x + dot.dx + DOT_RADIUS, dot.y + dot.dy)
				ctx.arc(dot.x + dot.dx, dot.y + dot.dy, DOT_RADIUS, 0, TAU)
			}
			ctx.fill()
			for (const dot of dots) {
				const weight = nearWeight(dot)
				if (weight === 0) continue
				const near = weight / MAX_TINT
				ctx.fillStyle = rgba(
					mixRgb(base, primary, near),
					alpha + (NEAR_ALPHA - alpha) * near,
				)
				ctx.beginPath()
				ctx.arc(
					dot.x + dot.dx,
					dot.y + dot.dy,
					DOT_RADIUS * (1 + (NEAR_SCALE - 1) * near),
					0,
					TAU,
				)
				ctx.fill()
			}
		}

		/** wake schedules a frame unless one is already in flight. */
		function wake(): void {
			if (running) return
			running = true
			active = true
			lastFrame = performance.now()
			frame = requestAnimationFrame(step)
		}

		/** park stops the loop: no frame stays scheduled. */
		function park(): void {
			if (frame) cancelAnimationFrame(frame)
			frame = 0
			running = false
			active = false
		}

		/** step eases every dot toward its target, paints, and either schedules the
		 * next frame or parks once the pointer has been still long enough. */
		function step(now: number): void {
			frame = 0
			if (!el.isConnected) {
				running = false
				active = false
				return
			}
			const dt = Math.min(Math.max(now - lastFrame, 8), 64)
			lastFrame = now
			const ease = 1 - Math.exp(-dt / EASE_MS)
			const target = pointer.inside ? 1 : 0
			strength += (target - strength) * ease
			easedX += (pointer.x - easedX) * ease
			easedY += (pointer.y - easedY) * ease
			let moving = Math.abs(target - strength) > 0.002
			for (const dot of dots) {
				const lean = pull(dot.x - easedX, dot.y - easedY, RADIUS, MAX_PULL)
				const ax = lean.x * strength - dot.dx
				const ay = lean.y * strength - dot.dy
				if (Math.abs(ax) > SETTLE_PX || Math.abs(ay) > SETTLE_PX) moving = true
				dot.dx += ax * ease
				dot.dy += ay * ease
			}
			paint()
			if (!moving && now - lastPointer >= IDLE_MS) {
				running = false
				active = false
				return
			}
			frame = requestAnimationFrame(step)
		}

		function onPointerMove(event: PointerEvent): void {
			if (still()) return
			const entered = !pointer.inside
			pointer.x = event.clientX
			pointer.y = event.clientY
			pointer.inside = true
			lastPointer = performance.now()
			if (entered) {
				easedX = pointer.x
				easedY = pointer.y
			}
			wake()
		}

		function onPointerLeave(): void {
			if (!pointer.inside) return
			pointer.inside = false
			lastPointer = performance.now()
			if (!still()) wake()
		}

		function onResize(): void {
			resize()
			if (!running) paint()
		}

		function onVisibility(): void {
			if (document.hidden) {
				pointer.inside = false
				strength = 0
				for (const dot of dots) {
					dot.dx = 0
					dot.dy = 0
				}
				park()
				return
			}
			colours = readColours()
			if (!running) paint()
		}

		function onMedia(): void {
			if (still()) {
				pointer.inside = false
				lastPointer = performance.now()
			}
			if (!running) paint()
		}

		resize()
		paint()

		// The theme tokens live in a style attribute on <html> (lib/theme/apply.ts),
		// so an attribute mutation is the theme, scheme and brand signal in one.
		const observer = new MutationObserver(() => {
			colours = readColours()
			if (!running) paint()
		})
		observer.observe(document.documentElement, {
			attributes: true,
			attributeFilter: ['style', 'class', 'data-theme'],
		})

		window.addEventListener('pointermove', onPointerMove, { passive: true })
		document.documentElement.addEventListener('pointerleave', onPointerLeave, {
			passive: true,
		})
		window.addEventListener('blur', onPointerLeave)
		window.addEventListener('resize', onResize, { passive: true })
		document.addEventListener('visibilitychange', onVisibility)
		motion.addEventListener('change', onMedia)
		coarse.addEventListener('change', onMedia)

		return () => {
			park()
			observer.disconnect()
			window.removeEventListener('pointermove', onPointerMove)
			document.documentElement.removeEventListener(
				'pointerleave',
				onPointerLeave,
			)
			window.removeEventListener('blur', onPointerLeave)
			window.removeEventListener('resize', onResize)
			document.removeEventListener('visibilitychange', onVisibility)
			motion.removeEventListener('change', onMedia)
			coarse.removeEventListener('change', onMedia)
		}
	}
</script>

<canvas
	bind:this={canvas}
	class="dot-field"
	aria-hidden="true"
	data-active={active ? 'true' : 'false'}
></canvas>

<style>
	/* Behind the page and out of its way: the shell paints above, and no
	 * pointer event ever lands here. */
	.dot-field {
		position: fixed;
		inset: 0;
		width: 100%;
		height: 100%;
		z-index: -1;
		pointer-events: none;
		display: block;
	}
</style>
