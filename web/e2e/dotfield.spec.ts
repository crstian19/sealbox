import { expect, type Page, test } from './fixtures.ts'

/**
 * The dot field is decoration: one canvas behind the page, never in the way of
 * a click, and cheap enough to run on an idle page. These tests drive the
 * promises the component makes, not its pixels: the screenshots are what show
 * the look.
 */

/** CANVAS is the one canvas the layout mounts. */
const CANVAS = 'canvas[aria-hidden="true"]'

/**
 * KNOWN is the console noise the signed-out instance already made before the
 * field existed: auth is off, so /api/v1/me answers 404 and the client reads it
 * as "signed out", and aurora's key label animation reads the children of a ref
 * the signed-out page never mounts. Every other message fails the test, a CSP
 * violation included.
 */
const KNOWN = [
	/status of 404 \(Not Found\) http:\/\/\S+\/api\/v1\/me$/,
	/reading 'children'/,
]

/** known says whether a console line is one of those. */
const known = (line: string): boolean =>
	KNOWN.some((pattern) => pattern.test(line))

/** dotTone averages the dots near the bottom right of the canvas, in RGB. The
 * ground is empty between dots, so only the painted dots count; the canvas is
 * behind the page, so page content over it changes nothing. */
async function dotTone(page: Page): Promise<string> {
	return page.evaluate(() => {
		const canvas = document.querySelector('canvas[aria-hidden="true"]')
		if (!canvas) return 'no canvas'
		const ctx = canvas.getContext('2d')
		if (!ctx) return 'no context'
		// The backing store is the CSS size times the (capped) pixel ratio.
		const ratio = canvas.width / window.innerWidth
		const x = Math.round((window.innerWidth - 40) * ratio - 24)
		const y = Math.round((window.innerHeight - 40) * ratio - 24)
		const data = ctx.getImageData(x, y, 48, 48).data
		let r = 0
		let g = 0
		let b = 0
		let n = 0
		for (let i = 0; i < data.length; i += 4) {
			if ((data[i + 3] ?? 0) > 8) {
				r += data[i] ?? 0
				g += data[i + 1] ?? 0
				b += data[i + 2] ?? 0
				n++
			}
		}
		if (n === 0) return 'no dots'
		return `${Math.round(r / n)} ${Math.round(g / n)} ${Math.round(b / n)}`
	})
}

/** luminance is the perceived brightness of a "r g b" tone. */
const luminance = (tone: string): number => {
	const [r = 0, g = 0, b = 0] = tone.split(' ').map(Number)
	return 0.2126 * r + 0.7152 * g + 0.0722 * b
}

/** countFrames wraps requestAnimationFrame before the first script runs, so a
 * parked loop asks for no frame at all: that is what keeps an idle page free. */
async function countFrames(page: Page): Promise<void> {
	await page.addInitScript(() => {
		const frames = { asked: 0 }
		const request = window.requestAnimationFrame.bind(window)
		window.requestAnimationFrame = (callback: FrameRequestCallback) => {
			frames.asked++
			return request(callback)
		}
		;(window as unknown as { __frames: { asked: number } }).__frames = frames
	})
}

/** framesAsked is how many frames the page has asked for so far. */
function framesAsked(page: Page): Promise<number> {
	return page.evaluate(
		() => (window as unknown as { __frames: { asked: number } }).__frames.asked,
	)
}

/** mounted waits until the field is live: the canvas only takes the viewport
 * width once the component ran, so a pointer move after it is never lost to
 * the hydration still in flight. */
async function mounted(page: Page): Promise<void> {
	await expect
		.poll(() =>
			page.evaluate(
				() =>
					document.querySelector<HTMLCanvasElement>(
						'canvas[aria-hidden="true"]',
					)?.width ?? 0,
			),
		)
		.toBeGreaterThan(300)
}

test('a hidden canvas sits behind the page and never takes a click', async ({
	page,
}) => {
	await page.goto('/')
	const dots = page.locator(CANVAS)
	await expect(dots).toHaveCount(1)
	await expect(dots).toHaveAttribute('aria-hidden', 'true')

	const box = await dots.evaluate((el) => {
		const style = getComputedStyle(el)
		const rect = el.getBoundingClientRect()
		return {
			pointerEvents: style.pointerEvents,
			position: style.position,
			zIndex: style.zIndex,
			width: rect.width,
			height: rect.height,
		}
	})
	expect(box.pointerEvents).toBe('none')
	expect(box.position).toBe('fixed')
	// Below the page, or the cards would sit under the decoration.
	expect(Number(box.zIndex)).toBeLessThan(0)
	expect(box.width).toBeGreaterThan(300)
	expect(box.height).toBeGreaterThan(300)

	// A real control under the canvas gets the click, and still works.
	await page.getByLabel('Secret', { exact: true }).fill('Behind the dots.')
	const create = page.getByRole('button', { name: 'Create link' })
	await create.scrollIntoViewIfNeeded()
	const centre = await create.boundingBox()
	expect(centre).not.toBeNull()
	const under = await page.evaluate(
		({ x, y }) => {
			const hit = document.elementFromPoint(x, y)
			if (!hit) return 'viewport'
			return hit.closest('canvas') ? 'canvas' : hit.tagName.toLowerCase()
		},
		{
			x: (centre?.x ?? 0) + (centre?.width ?? 0) / 2,
			y: (centre?.y ?? 0) + (centre?.height ?? 0) / 2,
		},
	)
	// "viewport" is a coordinate outside the window, which proves nothing.
	expect(under, 'the canvas is not what sits under the click').not.toMatch(
		/^(canvas|viewport)$/,
	)
	await create.click()
	await expect(
		page.getByRole('heading', { name: 'Your link is ready' }),
	).toBeVisible()
})

test('the dot field raises no console error', async ({ page }) => {
	const problems: string[] = []
	page.on('console', (message) => {
		if (message.type() !== 'error') return
		const line = `${message.text()} ${message.location().url}`
		if (!known(line)) problems.push(line)
	})
	page.on('pageerror', (error) => {
		const line = `pageerror ${error.message}`
		if (!known(line)) problems.push(line)
	})

	await page.goto('/')
	await page.getByLabel('Secret', { exact: true }).fill('Read me twice.')
	await page.getByRole('button', { name: 'Create link' }).click()
	await expect(
		page.getByRole('heading', { name: 'Your link is ready' }),
	).toBeVisible()

	// The reveal page draws the same ground, and it is where the theme changes
	// under the field's observer.
	const link = await page.locator('#link').inputValue()
	await page.goto(link)
	await page.getByRole('button', { name: 'Reveal secret' }).click()
	await expect(page.locator('.secret-box .real')).toBeVisible()
	await page.goto('/request')
	await expect(
		page.getByRole('heading', { name: 'Request a secret' }),
	).toBeVisible()
	await expect.poll(() => problems).toEqual([])
})

test('the loop parks once the pointer has been still', async ({
	page,
}, testInfo) => {
	test.skip(
		testInfo.project.name !== 'chromium',
		'a coarse pointer keeps the grid still, so it never starts',
	)
	// Count every animation frame the page asks for: a parked loop asks for
	// none, which is what keeps an idle page at zero cost.
	await countFrames(page)
	await page.goto('/')
	const dots = page.locator(CANVAS)
	await mounted(page)
	await expect(dots).toHaveAttribute('data-active', 'false')

	await page.mouse.move(320, 240)
	await page.mouse.move(640, 400)
	await expect(dots).toHaveAttribute('data-active', 'true')

	// Stillness plus the idle window: the loop stops on its own.
	await expect(dots).toHaveAttribute('data-active', 'false', { timeout: 5000 })
	const before = await framesAsked(page)
	await page.waitForTimeout(600)
	expect(
		await framesAsked(page),
		'no frame is scheduled once the loop parks',
	).toBe(before)
})

test('a hidden tab parks the loop', async ({ page }, testInfo) => {
	test.skip(
		testInfo.project.name !== 'chromium',
		'a coarse pointer keeps the grid still, so it never starts',
	)
	await countFrames(page)
	await page.goto('/')
	const dots = page.locator(CANVAS)
	await mounted(page)
	await page.mouse.move(320, 240)
	await page.mouse.move(640, 400)
	await expect(dots).toHaveAttribute('data-active', 'true')

	// Hide the page the way a background tab does: the flag plus the event.
	await page.evaluate(() => {
		Object.defineProperty(document, 'hidden', {
			configurable: true,
			get: () => true,
		})
		Object.defineProperty(document, 'visibilityState', {
			configurable: true,
			get: () => 'hidden',
		})
		document.dispatchEvent(new Event('visibilitychange'))
	})
	await expect(dots).toHaveAttribute('data-active', 'false')
	const before = await framesAsked(page)
	await page.waitForTimeout(600)
	expect(await framesAsked(page), 'a hidden page schedules nothing').toBe(
		before,
	)
})

test('reduced motion keeps the grid still', async ({ page }) => {
	await page.emulateMedia({ reducedMotion: 'reduce' })
	await page.goto('/')
	const dots = page.locator(CANVAS)
	await expect(dots).toHaveAttribute('data-active', 'false')
	await page.mouse.move(300, 300)
	await page.mouse.move(760, 520)
	await page.waitForTimeout(500)
	await expect(dots).toHaveAttribute('data-active', 'false')
})

test('the dots follow the palette when the scheme changes', async ({
	page,
}) => {
	await page.goto('/')
	// The palette lands on <html> once the theme read the brand colour.
	await expect
		.poll(() =>
			page.evaluate(() =>
				getComputedStyle(document.documentElement)
					.getPropertyValue('--theme-seed')
					.trim(),
			),
		)
		.toMatch(/^#[0-9a-f]{6}$/)

	const light = await dotTone(page)
	expect(light).toMatch(/^\d+ \d+ \d+$/)

	// A scheme change is a palette change: the field repaints without a reload.
	await page.emulateMedia({ colorScheme: 'dark' })
	await expect.poll(() => dotTone(page), { timeout: 3000 }).not.toBe(light)
	const dark = await dotTone(page)
	// Dark text on a light ground becomes light dots on a dark one.
	expect(luminance(dark)).toBeGreaterThan(luminance(light) + 60)
})

test('a coarse pointer keeps the grid still', async ({ page }, testInfo) => {
	test.skip(
		testInfo.project.name === 'chromium',
		'only a phone project has no hover',
	)
	await page.goto('/')
	const dots = page.locator(CANVAS)
	await page.touchscreen.tap(200, 300)
	await page.touchscreen.tap(240, 420)
	await page.waitForTimeout(500)
	await expect(dots).toHaveAttribute('data-active', 'false')
})
