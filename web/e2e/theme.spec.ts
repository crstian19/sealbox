import { expect, type Page, test } from '@playwright/test'

// The Material You picker: one seed colour generates the palette. These tests
// drive the real picker on the default instance (chromium and mobile) and
// check the tokens the browser actually painted.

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

/** primaryButton returns the painted background of the first primary button. */
async function primaryButton(page: Page): Promise<string> {
	return page
		.locator('.btn-primary')
		.first()
		.evaluate((element) => getComputedStyle(element).backgroundColor)
}

/** applied waits for the palette: --theme-seed only exists once the theme
 * read the brand colour (the stylesheet the layout mounts) and painted. */
async function applied(page: Page): Promise<void> {
	await expect.poll(() => token(page, '--theme-seed')).toMatch(/^#[0-9a-f]{6}$/)
}

/** storedChoice reads the persisted theme choice. */
async function storedChoice(page: Page): Promise<string | null> {
	return page.evaluate(() => localStorage.getItem('sealbox.theme'))
}

test('opens with the keyboard and applies a preset', async ({ page }) => {
	await page.goto('/')
	await applied(page)
	const trigger = page.getByRole('button', { name: 'Theme', exact: true })
	await expect(trigger).toBeVisible()
	const before = await token(page, '--color-primary')
	const buttonBefore = await primaryButton(page)

	await trigger.focus()
	await page.keyboard.press('Enter')
	await expect(page.getByTestId('theme-panel')).toBeVisible()

	// Tab walks into the popover: the brand swatch first, then the presets.
	let focused = ''
	for (let presses = 0; presses < 4; presses++) {
		await page.keyboard.press('Tab')
		focused = await page.evaluate(
			() =>
				(document.activeElement as HTMLElement | null)?.dataset.testid ?? '',
		)
		if (focused === 'theme-preset-blue') break
	}
	expect(focused, 'the keyboard reaches the preset swatches').toBe(
		'theme-preset-blue',
	)
	await page.keyboard.press('Enter')

	// The palette and the primary button both follow the chosen seed.
	await expect.poll(() => token(page, '--color-primary')).not.toBe(before)
	await expect.poll(() => primaryButton(page)).not.toBe(buttonBefore)
	await expect(page.getByTestId('theme-preset-blue')).toHaveAttribute(
		'aria-pressed',
		'true',
	)

	// Reloading keeps the choice.
	const chosen = await token(page, '--color-primary')
	const stored = await storedChoice(page)
	expect(stored).toContain('#0b57d0')
	await page.reload()
	await applied(page)
	await expect.poll(() => token(page, '--color-primary')).toBe(chosen)
	await expect(page.getByTestId('theme-preset-blue')).toHaveAttribute(
		'aria-pressed',
		'true',
	)
})

test('switches between light, dark and the system', async ({ page }) => {
	await page.goto('/')
	await applied(page)
	await page.getByTestId('theme-picker').click()

	await page.getByRole('radio', { name: 'Dark' }).check()
	await expect
		.poll(() =>
			page.evaluate(
				() => getComputedStyle(document.documentElement).colorScheme,
			),
		)
		.toBe('dark')
	const dark = await token(page, '--color-base-100')

	await page.getByRole('radio', { name: 'Light' }).check()
	await expect
		.poll(() =>
			page.evaluate(
				() => getComputedStyle(document.documentElement).colorScheme,
			),
		)
		.toBe('light')
	const light = await token(page, '--color-base-100')
	expect(light).not.toBe(dark)

	// The mode survives a reload, and System follows the emulated OS.
	expect(await storedChoice(page)).toContain('"mode":"light"')
	await page.emulateMedia({ colorScheme: 'dark' })
	await page.getByRole('radio', { name: 'System' }).check()
	await expect
		.poll(() =>
			page.evaluate(
				() => getComputedStyle(document.documentElement).colorScheme,
			),
		)
		.toBe('dark')
	await page.reload()
	await expect
		.poll(() =>
			page.evaluate(
				() => getComputedStyle(document.documentElement).colorScheme,
			),
		)
		.toBe('dark')
	await page.emulateMedia({ colorScheme: 'light' })
	await expect
		.poll(() =>
			page.evaluate(
				() => getComputedStyle(document.documentElement).colorScheme,
			),
		)
		.toBe('light')
})

test('generates a palette from a custom colour', async ({ page }) => {
	await page.goto('/')
	await applied(page)
	const before = await token(page, '--color-primary')
	await page.getByTestId('theme-picker').click()

	await page.getByTestId('theme-custom').fill('#2e7d32')
	await expect.poll(() => token(page, '--theme-seed')).toBe('#2e7d32')
	await expect.poll(() => token(page, '--color-primary')).not.toBe(before)

	// The picker marks no preset as pressed: the seed is a custom one.
	await expect(page.getByTestId('theme-preset-brand')).toHaveAttribute(
		'aria-pressed',
		'false',
	)

	const chosen = await token(page, '--color-primary')
	await page.reload()
	await applied(page)
	await expect.poll(() => token(page, '--color-primary')).toBe(chosen)
})

test('returns to the brand colour', async ({ page }) => {
	await page.goto('/')
	await applied(page)
	const brand = await token(page, '--color-primary')
	await page.getByTestId('theme-picker').click()
	await page.getByTestId('theme-preset-teal').click()
	await expect.poll(() => token(page, '--color-primary')).not.toBe(brand)

	await page.getByTestId('theme-preset-brand').click()
	await expect.poll(() => token(page, '--color-primary')).toBe(brand)
	await expect(page.getByTestId('theme-preset-brand')).toHaveAttribute(
		'aria-pressed',
		'true',
	)
})
