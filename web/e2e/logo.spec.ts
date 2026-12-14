import { expect, type Page, test } from './fixtures.ts'

// The sealbox mark on an instance with no branding (the `logo` project in
// playwright.config.ts): the header carries the horizontal lockup inline and
// the footer keeps the signature tile. The body follows the painted polarity
// (ink on light, paper on dark) while the flipper follows the theme primary.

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

/** fills reads the computed fill of one part of the inline mark and the
 * primary token resolved to the same rgb form the browser reports. */
async function fills(page: Page): Promise<{
	body: string
	wordmark: string
	flipper: string
	primary: string
}> {
	return page.evaluate(() => {
		const part = (name: string) =>
			document.querySelector(`header a.brand svg [data-part="${name}"]`)
		const probe = document.createElement('span')
		probe.style.color = 'var(--color-primary)'
		document.body.append(probe)
		const primary = getComputedStyle(probe).color
		probe.remove()
		return {
			body: getComputedStyle(part('body') as Element).fill,
			wordmark: getComputedStyle(part('wordmark') as Element).fill,
			flipper: getComputedStyle(part('flipper') as Element).fill,
			primary,
		}
	})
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
	const radio = page.getByRole('radio', { name: mode, exact: true })
	await expect(radio).toBeAttached()
	await radio.click()
	await expect
		.poll(() =>
			page.evaluate(
				() => getComputedStyle(document.documentElement).colorScheme,
			),
		)
		.toBe(mode.toLowerCase())
}

test('the header shows the inline lockup under its accessible name', async ({
	page,
}) => {
	await page.goto('/')
	await applied(page)

	const brand = page.locator(HEADER)
	await expect(brand).toHaveAccessibleName('sealbox')
	const mark = brand.locator('svg[data-logo="lockup"]')
	await expect(mark).toBeVisible()
	await expect(brand.locator('img')).toHaveCount(0)
	await expect(mark.locator('path')).toHaveCount(3)

	// Sized like a header logo, not stretched: 44 px on desktop, 36 px on a
	// phone, where the same lockup has to share the row with the controls.
	const width = page.viewportSize()?.width ?? 1280
	const expected = width <= 639 ? 36 : 44
	const box = await mark.boundingBox()
	expect(box?.height, 'the lockup height').toBeGreaterThanOrEqual(expected - 1)
	expect(box?.height, 'the lockup height').toBeLessThanOrEqual(expected + 1)
	// The wordmark lives in the artwork, so the name is not printed twice.
	expect((await brand.textContent())?.trim()).toBe('')
})

test('a fresh browser defaults to the terminal preset and green flipper', async ({
	page,
}) => {
	await page.goto('/')
	await applied(page)

	await expect.poll(() => token(page, '--theme-seed')).toBe('#b4f23a')
	const { body, wordmark, flipper, primary } = await fills(page)
	expect(flipper, 'the flipper follows the primary').toBe(primary)
	expect(wordmark, 'the wordmark uses the ink body').toBe('rgb(17, 17, 17)')
	expect(body, 'the body uses the ink on light').toBe('rgb(17, 17, 17)')
	// And the default primary really is terminal green, not the old blue.
	const hex = await token(page, '--color-primary')
	const [r, g, b] = [1, 3, 5].map((i) =>
		Number.parseInt(hex.slice(i, i + 2), 16),
	)
	expect(g ?? 0, `primary ${hex} is green`).toBeGreaterThan(r ?? 0)
	expect(g ?? 0, `primary ${hex} is green`).toBeGreaterThan(b ?? 0)
})

test('the lockup follows the painted theme, not the operating system', async ({
	page,
}) => {
	await page.goto('/')
	await applied(page)
	const mark = page.locator(`${HEADER} svg`)

	await chooseTheme(page, 'Dark')
	await expect
		.poll(async () => (await fills(page)).body)
		.toBe('rgb(245, 245, 240)')
	expect((await fills(page)).wordmark).toBe('rgb(245, 245, 240)')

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
	expect((await fills(page)).body).toBe('rgb(245, 245, 240)')

	await chooseTheme(page, 'Light')
	await expect
		.poll(async () => (await fills(page)).body)
		.toBe('rgb(17, 17, 17)')
	await page.emulateMedia({ colorScheme: 'dark' })
	await expect
		.poll(() =>
			page.evaluate(
				() => getComputedStyle(document.documentElement).colorScheme,
			),
		)
		.toBe('light')
	expect((await fills(page)).body).toBe('rgb(17, 17, 17)')
	await expect(mark).toHaveCount(1)
})

test('the chosen theme keeps its mark across a reload', async ({ page }) => {
	await page.goto('/')
	await applied(page)
	await chooseTheme(page, 'Dark')
	await page.reload()
	await applied(page)
	// The polarity is settled before the first paint (initTheme), so a reload
	// in dark mode does not flash the ink artwork on a dark header.
	await expect
		.poll(async () => (await fills(page)).body)
		.toBe('rgb(245, 245, 240)')
})

test('the footer keeps the sealbox signature tile in both polarities', async ({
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
