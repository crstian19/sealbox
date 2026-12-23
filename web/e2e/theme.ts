import { expect, type Page } from './fixtures.ts'

/** token reads one custom property the palette set on <html>. */
export function token(page: Page, name: string): Promise<string> {
	return page.evaluate(
		(property) =>
			getComputedStyle(document.documentElement)
				.getPropertyValue(property)
				.trim(),
		name,
	)
}

/** applied waits for the palette: --theme-seed only exists once the theme read
 * the brand colour (the stylesheet the layout mounts) and painted. */
export async function applied(page: Page): Promise<void> {
	await expect.poll(() => token(page, '--theme-seed')).toMatch(/^#[0-9a-f]{6}$/)
}

/** openPanel opens the theme picker, unless it is open, and returns it. */
export async function openPanel(page: Page) {
	const panel = page.getByTestId('theme-panel')
	if (!(await panel.isVisible())) {
		await page.getByTestId('theme-picker').click()
		await expect(panel).toBeVisible()
	}
	// The panel fills its content on the toggle event, after it is visible.
	await expect(page.getByTestId('theme-preset-blue')).toBeAttached()
	return panel
}
