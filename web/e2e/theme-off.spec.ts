import { expect, type Page, test } from './fixtures.ts'

// The instance that fixes its colour (SEALBOX_THEME_PICKER=false, green brand
// stylesheet) and brings its own logo and favicon: the user gets no picker, the
// palette still comes from the brand colour, and the company artwork replaces
// the sealbox one, so a company keeps its identity.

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
	// The language and the light and dark switches are still there: only the
	// picker is gone.
	await expect(page.getByTestId('theme-toggle')).toBeVisible()
	await expect(page.getByRole('combobox')).toHaveCount(1)
})

test('a configured logo and favicon replace the sealbox ones', async ({
	page,
}) => {
	await page.goto('/')

	// The header keeps the instance name as the accessible name and shows the
	// company logo, never the default sealbox artwork next to it.
	const brand = page.locator('header a.brand')
	await expect(brand).toHaveAccessibleName('sealbox')
	await expect(brand.locator('img')).toHaveAttribute('src', '/brand/logo')
	await expect(brand.locator('img[src^="/logo/"]')).toHaveCount(0)
	await expect(brand.locator('img')).toHaveJSProperty('complete', true)
	// The inline sealbox mark is not rendered next to the company logo.
	await expect(brand.locator('svg[data-logo]')).toHaveCount(0)

	// The tab icon is theirs too: the shell links /brand/favicon and the
	// default set is not also linked.
	await expect(
		page.locator('head link[rel="icon"][href="/brand/favicon"]'),
	).toHaveCount(1)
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
