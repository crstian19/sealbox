import { expect, type Page, test } from './fixtures.ts'

// The instance runs with SEALBOX_THEME_STYLE=material: a fresh browser starts
// in Material with no stored choice, and the style control shows it.

async function token(page: Page, name: string): Promise<string> {
	return page.evaluate(
		(property) =>
			getComputedStyle(document.documentElement)
				.getPropertyValue(property)
				.trim(),
		name,
	)
}

async function applied(page: Page): Promise<void> {
	await expect.poll(() => token(page, '--theme-seed')).toMatch(/^#[0-9a-f]{6}$/)
}

test('the env default starts the browser in Material', async ({ page }) => {
	await page.goto('/')
	await applied(page)
	expect(
		await page.evaluate(() => localStorage.getItem('sealbox.theme')),
	).toBeNull()
	// The palette is the tinted Material one, not the neutral default.
	expect(await token(page, '--bg')).toBe('#f8fbe8')
	expect(await token(page, '--color-primary')).toBe('#486800')

	await page.getByTestId('theme-picker').click()
	const control = page.getByRole('radiogroup', { name: 'Style' })
	await expect(
		control.getByRole('radio', { name: 'Material', exact: true }),
	).toHaveAttribute('aria-checked', 'true')

	// A person can still switch back to Neutral; that choice survives reload.
	await control.getByRole('radio', { name: 'Neutral', exact: true }).click()
	await expect.poll(() => token(page, '--bg')).toBe('#f7f7f7')
	await page.reload()
	await applied(page)
	await expect.poll(() => token(page, '--bg')).toBe('#f7f7f7')
})
