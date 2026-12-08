import { expect, type Page, test } from '@playwright/test'

// The instance that fixes its colour (SEALBOX_THEME_PICKER=false, green brand
// stylesheet): the user gets no picker and the palette still comes from the
// brand colour, so a company keeps its identity.

/** token reads one custom property the palette set on <html>. */
async function token(page: Page, name: string): Promise<string> {
	return page.evaluate(
		(property) =>
			getComputedStyle(document.documentElement)
				.getPropertyValue(property)
				.trim(),
		name,
	)
}

test('hides the picker', async ({ page }) => {
	await page.goto('/')
	await expect(page.getByTestId('theme-picker')).toHaveCount(0)
	await expect(page.getByTestId('theme-panel')).toHaveCount(0)
	await expect(
		page.getByRole('button', { name: 'Theme', exact: true }),
	).toHaveCount(0)
	// The language switch is still there: only the picker is gone.
	await expect(page.getByRole('combobox')).toHaveCount(1)
})

test('applies the brand colour with no picker', async ({ page }) => {
	await page.goto('/')
	// The brand stylesheet of this instance sets a green, so the seed cannot be
	// the sealbox default fallback.
	await expect.poll(() => token(page, '--theme-seed')).not.toBe('#4e56d3')
	await expect.poll(() => token(page, '--theme-seed')).toMatch(/^#[0-9a-f]{6}$/)

	// The aurora keys are themed from the same palette, so the accent they
	// light up with is the green the brand stylesheet asked for.
	const accent = await token(page, '--aurora-accent')
	expect(accent).toMatch(/^#[0-9a-f]{6}$/)
	const [r, g, b] = [1, 3, 5].map((i) =>
		Number.parseInt(accent.slice(i, i + 2), 16),
	)
	expect(
		g,
		`--aurora-accent ${accent} follows the green brand`,
	).toBeGreaterThan(r ?? 0)
	expect(g).toBeGreaterThan(b ?? 0)
	// The create key is there and usable: only the picker is gone.
	await expect(page.getByRole('button', { name: 'Create link' })).toBeVisible()
})
