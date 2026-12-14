import { expect, type Page, test } from './fixtures.ts'

// The instance runs with SEALBOX_BRAND_PRESET=lacre and the picker on: a
// change to the appearance or style must not freeze the implicit preset seed
// in storage, so reloading keeps following the operator's preset.

async function token(page: Page, name: string): Promise<string> {
	return page.evaluate(
		(property) =>
			getComputedStyle(document.documentElement)
				.getPropertyValue(property)
				.trim(),
		name,
	)
}

test('a mode-only change keeps following the instance preset on reload', async ({
	page,
}) => {
	await page.goto('/')
	await expect.poll(() => token(page, '--theme-seed')).toBe('#e0412f')

	await page.getByTestId('theme-picker').click()
	await expect(page.getByTestId('theme-preset-lacre')).toHaveAttribute(
		'aria-pressed',
		'true',
	)
	await page.getByRole('radio', { name: 'Dark', exact: true }).click()
	await expect
		.poll(() =>
			page.evaluate(
				() => getComputedStyle(document.documentElement).colorScheme,
			),
		)
		.toBe('dark')

	const raw = await page.evaluate(() => localStorage.getItem('sealbox.theme'))
	expect(raw).toBeTruthy()
	expect(raw).not.toContain('#e0412f')
	expect(JSON.parse(raw ?? '{}')).toEqual({
		mode: 'dark',
		style: 'neutral',
	})

	await page.reload()
	await expect.poll(() => token(page, '--theme-seed')).toBe('#e0412f')
	await expect
		.poll(() =>
			page.evaluate(
				() => getComputedStyle(document.documentElement).colorScheme,
			),
		)
		.toBe('dark')
	await page.getByTestId('theme-picker').click()
	await expect(page.getByTestId('theme-preset-lacre')).toHaveAttribute(
		'aria-pressed',
		'true',
	)
})
