import { expect, test } from './fixtures.ts'
import { touchTap } from './touch.ts'

// With reduced motion the page is still: no transition is created and no
// infinite animation keeps running. A static spinner and its text still say
// that something is happening.

test('reduced motion leaves no transition or endless animation alive', async ({
	page,
}) => {
	await page.emulateMedia({ reducedMotion: 'reduce' })
	await page.route('**/api/secrets', (route) =>
		route.fulfill({ status: 503, json: { status: 503 } }),
	)
	await page.goto('/')
	await page.getByLabel('Secret', { exact: true }).fill('reduced motion')
	await touchTap(page.getByRole('button', { name: 'Create link' }))
	await expect(page.locator('form [role="alert"]')).toBeVisible()
	await expect(page.locator('.key.retry')).toBeVisible()

	// The state change above would start a transition or an appear animation
	// without the rule; nothing may be running or waiting now.
	await page.waitForTimeout(300)
	const state = await page.evaluate(() => {
		const live: string[] = []
		for (const element of document.querySelectorAll('*')) {
			const style = getComputedStyle(element)
			if (style.transitionProperty !== 'none')
				live.push(
					`${element.tagName.toLowerCase()}.${element.className}: transition ${style.transitionProperty}`,
				)
			if (style.animationName !== 'none')
				live.push(
					`${element.tagName.toLowerCase()}.${element.className}: animation ${style.animationName}`,
				)
		}
		const animations = document
			.getAnimations()
			.filter((a) => a.playState === 'running' || a.pending)
			.map(
				(a) =>
					`${a.constructor.name} ${a.playState} pending=${a.pending} ${String(a.effect?.target ?? '')}`,
			)
		return { live, animations }
	})
	expect(state.live).toEqual([])
	expect(state.animations).toEqual([])
})

test('the spinner stays a visible still ring under reduced motion', async ({
	page,
}) => {
	await page.emulateMedia({ reducedMotion: 'reduce' })
	await page.goto('/')
	await page.getByLabel('Secret', { exact: true }).fill('reduced spinner')
	await touchTap(page.getByRole('button', { name: 'Create link' }))
	await expect(
		page.getByRole('heading', { name: 'Your link is ready' }),
	).toBeVisible()
	const link = await page.locator('#link').inputValue()

	// Hold the metadata read so the checking state stays on screen.
	await page.route('**/api/secrets/*/meta', async (route) => {
		await new Promise((resolve) => setTimeout(resolve, 1000))
		await route.continue()
	})
	await page.goto(link, { waitUntil: 'domcontentloaded' })
	const ring = page.locator('.spinner')
	await expect(ring).toBeVisible()
	const look = await ring.evaluate((element) => {
		const style = getComputedStyle(element)
		const box = element.getBoundingClientRect()
		return {
			animation: style.animationName,
			width: box.width,
			height: box.height,
			stroke: style.borderTopColor,
			gap: style.borderRightColor,
			text: element.parentElement?.textContent ?? '',
		}
	})
	expect(look.animation).toBe('none')
	expect(look.width).toBeGreaterThanOrEqual(12)
	expect(look.height).toBeGreaterThanOrEqual(12)
	// The gap in the ring is the static cue that it is a progress indicator.
	expect(look.gap).not.toBe(look.stroke)
	expect(look.text).toContain('Checking')
	await expect(
		page.getByRole('button', { name: 'Reveal secret' }),
	).toBeVisible()
})
