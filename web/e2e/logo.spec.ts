import { expect, type Page, test } from './fixtures.ts'

// The sealbox mark on an instance with no branding (the `logo` project in
// playwright.config.ts): the header carries the horizontal lockup and the
// footer keeps the signature. The artwork comes in two polarities, and the one
// in use follows the theme the app painted, not the operating system: the
// picker can fix the palette either way.

const HEADER = 'header a.brand'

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

/** applied waits for the palette: --theme-seed only exists once the theme read
 * the brand colour and painted. */
async function applied(page: Page): Promise<void> {
	await expect.poll(() => token(page, '--theme-seed')).toMatch(/^#[0-9a-f]{6}$/)
}

/** chooseTheme picks light or dark in the picker panel. The panel is a native
 * popover that stays open after a pick, and the trigger would only close it. */
async function chooseTheme(page: Page, mode: 'Light' | 'Dark'): Promise<void> {
	const panel = page.getByTestId('theme-panel')
	if (!(await panel.isVisible())) {
		await page.getByTestId('theme-picker').click()
		await expect(panel).toBeVisible()
	}
	// The panel fills its content on the toggle event, after it is visible.
	const tab = page.getByRole('tab', { name: mode, exact: true })
	await expect(tab).toBeAttached()
	await tab.click()
	await expect
		.poll(() =>
			page.evaluate(
				() => getComputedStyle(document.documentElement).colorScheme,
			),
		)
		.toBe(mode.toLowerCase())
}

test('the header shows the lockup under its accessible name', async ({
	page,
}) => {
	await page.goto('/')
	await applied(page)

	const brand = page.locator(HEADER)
	await expect(brand).toHaveAccessibleName('sealbox')
	const mark = brand.locator('img')
	await expect(mark).toHaveAttribute('src', '/logo/lockup-horizontal-color.svg')

	// Sized like a header logo, not stretched: about 28 to 32 px high.
	const box = await mark.boundingBox()
	expect(box?.height, 'the lockup height').toBeGreaterThanOrEqual(28)
	expect(box?.height, 'the lockup height').toBeLessThanOrEqual(32)
	// The file arrived and painted: an empty box would mean a 404 or a broken
	// SVG, which the attribute check above cannot see.
	expect(
		await mark.evaluate((img) => (img as HTMLImageElement).naturalWidth),
	).toBeGreaterThan(0)
	// The wordmark lives in the artwork, so the name is not printed twice.
	expect((await brand.textContent())?.trim()).toBe('')
})

test('the lockup follows the theme, not the operating system', async ({
	page,
}) => {
	await page.goto('/')
	await applied(page)
	const mark = page.locator(`${HEADER} img`)

	await chooseTheme(page, 'Dark')
	await expect(mark).toHaveAttribute(
		'src',
		'/logo/lockup-horizontal-on-dark.svg',
	)

	// The OS now says light and the palette stays dark: the mark keeps the
	// paper seal, so it never turns into ink on a dark header.
	await page.emulateMedia({ colorScheme: 'light' })
	await expect
		.poll(() =>
			page.evaluate(
				() => getComputedStyle(document.documentElement).colorScheme,
			),
		)
		.toBe('dark')
	await expect(mark).toHaveAttribute(
		'src',
		'/logo/lockup-horizontal-on-dark.svg',
	)

	await chooseTheme(page, 'Light')
	await expect(mark).toHaveAttribute('src', '/logo/lockup-horizontal-color.svg')
	await page.emulateMedia({ colorScheme: 'dark' })
	await expect
		.poll(() =>
			page.evaluate(
				() => getComputedStyle(document.documentElement).colorScheme,
			),
		)
		.toBe('light')
	await expect(mark).toHaveAttribute('src', '/logo/lockup-horizontal-color.svg')
})

test('the chosen theme keeps its mark across a reload', async ({ page }) => {
	await page.goto('/')
	await applied(page)
	await chooseTheme(page, 'Dark')
	await page.reload()
	await applied(page)
	// The polarity is settled before the first paint (initTheme), so a reload
	// in dark mode does not flash the ink artwork on a dark header.
	await expect(page.locator(`${HEADER} img`)).toHaveAttribute(
		'src',
		'/logo/lockup-horizontal-on-dark.svg',
	)
})

test('the footer keeps the sealbox signature in both polarities', async ({
	page,
}) => {
	await page.goto('/')
	await applied(page)

	const sig = page.locator('a.sig')
	await expect(sig).toHaveAttribute('href', 'https://sealbox.fyi')
	await expect(sig).toContainText('sealbox')
	// Below the size where the illustration alone is legible, the kit asks for
	// the tile: it is polarity-independent, so the dark header keeps it too.
	await expect(sig.locator('img')).toHaveAttribute(
		'src',
		'/logo/symbol-tile.svg',
	)

	await chooseTheme(page, 'Dark')
	await expect(sig.locator('img')).toHaveAttribute(
		'src',
		'/logo/symbol-tile.svg',
	)
})
