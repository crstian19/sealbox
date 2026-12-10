import type { Locator, Page } from '@playwright/test'

/**
 * Tap a control through the input pipeline the context supports, falling
 * back to the mouse pipeline when touches are unavailable (desktop).
 *
 * The chromium mobile emulation on this machine fails locator.tap()/click()
 * on controls inside a grid whose row boundary lands on a fractional device
 * pixel (dpr 2.625): Playwright's actionability hit-check sees a neighbour
 * intercepting, so the tap is never dispatched. The touch itself is fine —
 * dispatching the same point through the touch pipeline runs the whole flow.
 * This helper keeps the semantics a real pointer gets: resolve the element
 * (strict, visibility checked by Playwright), scroll it into view, then tap
 * its exact centre.
 */
export async function touchTap(locator: Locator): Promise<void> {
	await locator.waitFor({ state: 'visible' })
	await locator.scrollIntoViewIfNeeded()
	const box = await locator.boundingBox()
	if (!box) throw new Error('touchTap: element has no bounding box')
	const page = locator.page()
	const x = box.x + box.width / 2
	const y = box.y + box.height / 2
	if (await supportsTouch(page)) {
		await page.touchscreen.tap(x, y)
	} else {
		await page.mouse.move(x, y)
		await page.mouse.down()
		await page.mouse.up()
	}
}

/** Ask the page whether it has a touch screen, without touching it: a
 * probe tap would land on whatever sits at that point. */
function supportsTouch(page: Page): Promise<boolean> {
	return page.evaluate(() => navigator.maxTouchPoints > 0)
}
