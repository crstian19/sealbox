import type { Page } from './fixtures.ts'

/** settle waits for the page's finite animations (a card settling in, a theme
 * repaint), so nothing is measured or tapped while it still moves. */
export async function settle(page: Page): Promise<void> {
	await page.evaluate(async () => {
		const finite = document.getAnimations().filter((animation) => {
			const end = animation.effect?.getComputedTiming().endTime
			return end !== undefined && end !== null && Number.isFinite(end)
		})
		await Promise.all(
			finite.map((animation) => animation.finished.catch(() => undefined)),
		)
	})
}
