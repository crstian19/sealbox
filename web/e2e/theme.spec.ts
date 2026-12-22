import { expect, type Page, test } from './fixtures.ts'

// The Material You picker: one seed colour generates the palette. These tests
// drive the real picker on the default instance (chromium and mobile) and
// check the tokens the browser actually painted. The appearance switch is
// aurora's SegmentedControl, so its options are radios.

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

/** accent is the colour the aurora keys light up with (--aurora-accent). */
async function accent(page: Page): Promise<string> {
	return token(page, '--aurora-accent')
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
	const accentBefore = await accent(page)

	await trigger.focus()
	await page.keyboard.press('Enter')
	await expect(page.getByTestId('theme-panel')).toBeVisible()

	// The panel fills its content on the toggle event, after the popover is
	// already visible: wait for the swatches, or the first Tab walks past the
	// still-empty panel and out of it.
	await expect(page.getByTestId('theme-preset-blue')).toBeAttached()

	// Tab walks into the popover: the brand swatch first, then the presets.
	let focused = ''
	for (let presses = 0; presses < 6; presses++) {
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

	// The palette and the accent the aurora keys use both follow the seed.
	await expect.poll(() => token(page, '--color-primary')).not.toBe(before)
	await expect.poll(() => accent(page)).not.toBe(accentBefore)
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
	// The panel is only built while it is open, so reopen it to read the mark.
	await page.getByTestId('theme-picker').click()
	await expect(page.getByTestId('theme-preset-blue')).toHaveAttribute(
		'aria-pressed',
		'true',
	)
})

test('switches between light, dark and the system', async ({ page }) => {
	await page.goto('/')
	await applied(page)
	await page.getByTestId('theme-picker').click()

	await page.getByRole('radio', { name: 'Dark' }).click()
	await expect
		.poll(() =>
			page.evaluate(
				() => getComputedStyle(document.documentElement).colorScheme,
			),
		)
		.toBe('dark')
	const dark = await token(page, '--color-base-100')

	await page.getByRole('radio', { name: 'Light' }).click()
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
	await page.getByRole('radio', { name: 'System' }).click()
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

test('brand presets and swatches recolour the primary and the flipper', async ({
	page,
}) => {
	await page.goto('/')
	await applied(page)

	/** markFills returns the flipper and the resolved primary token. */
	const markFills = () =>
		page.evaluate(() => {
			const flipper = document.querySelector(
				'header a.brand svg [data-part="flipper"]',
			)
			const probe = document.createElement('span')
			probe.style.color = 'var(--color-primary)'
			document.body.append(probe)
			const primary = getComputedStyle(probe).color
			probe.remove()
			return {
				flipper: getComputedStyle(flipper as Element).fill,
				primary,
			}
		})

	const expected = [
		['terminal', '#b4f23a'],
		['lacre', '#e0412f'],
		['ciruela', '#ff7a9a'],
	] as const
	const panel = page.getByTestId('theme-panel')
	if (!(await panel.isVisible())) await page.getByTestId('theme-picker').click()
	await expect(panel).toBeVisible()
	const fillsSeen = new Set<string>()
	for (const [id, seed] of expected) {
		await expect(page.getByTestId(`theme-preset-${id}`)).toBeAttached()
		await page.getByTestId(`theme-preset-${id}`).click()
		await expect.poll(() => token(page, '--theme-seed')).toBe(seed)
		await expect
			.poll(async () => {
				const value = await markFills()
				return value.flipper === value.primary
			})
			.toBe(true)
		await expect(page.getByTestId(`theme-preset-${id}`)).toHaveAttribute(
			'aria-pressed',
			'true',
		)
		fillsSeen.add((await markFills()).flipper)
		// The flipper follows the primary, not a hard-coded preset colour.
		expect((await markFills()).flipper).not.toBe('none')
	}
	expect(fillsSeen.size, 'each preset paints a different flipper').toBe(3)

	// A generic swatch changes the flipper too, and survives a reload.
	await page.getByTestId('theme-preset-blue').click()
	await expect.poll(() => token(page, '--theme-seed')).toBe('#0b57d0')
	await expect
		.poll(async () => {
			const { flipper, primary } = await markFills()
			return flipper === primary
		})
		.toBe(true)
	const chosen = await token(page, '--color-primary')
	const flipper = await page
		.locator('header a.brand svg [data-part="flipper"]')
		.evaluate((el) => getComputedStyle(el).fill)
	expect(flipper).not.toBe('none')
	await page.reload()
	await applied(page)
	await expect.poll(() => token(page, '--color-primary')).toBe(chosen)
	await expect
		.poll(() =>
			page
				.locator('header a.brand svg [data-part="flipper"]')
				.evaluate((el) => getComputedStyle(el).fill),
		)
		.toBe(flipper)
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

test('the header button switches between light and dark and keeps the choice', async ({
	page,
}) => {
	const scheme = () =>
		page.evaluate(() => getComputedStyle(document.documentElement).colorScheme)
	await page.emulateMedia({ colorScheme: 'dark' })
	await page.goto('/')
	const toggle = page.getByTestId('theme-toggle')
	// Nobody chose yet: the page and the button follow the system.
	await expect(toggle).toHaveAccessibleName('Switch to light theme')
	await expect.poll(scheme).toBe('dark')
	await page.emulateMedia({ colorScheme: 'light' })
	await expect(toggle).toHaveAccessibleName('Switch to dark theme')

	await toggle.click()
	await expect.poll(scheme).toBe('dark')
	await expect(toggle).toHaveAccessibleName('Switch to light theme')
	await page.reload()
	await expect.poll(scheme).toBe('dark')
	await expect(toggle).toHaveAccessibleName('Switch to light theme')

	// The keyboard works too, and the panel shows the same choice.
	await toggle.focus()
	await page.keyboard.press('Enter')
	await expect.poll(scheme).toBe('light')
	await page.getByTestId('theme-picker').click()
	await expect(
		page.getByRole('radio', { name: 'Light', exact: true }),
	).toHaveAttribute('aria-checked', 'true')
})

test('the header controls stay in one row on a narrow phone', async ({
	page,
}) => {
	test.skip(
		test.info().project.name !== 'chromium',
		'one viewport walk covers every width',
	)
	for (const lang of ['en', 'es', 'fr', 'de', 'pt']) {
		await page.setViewportSize({ width: 320, height: 700 })
		await page.goto('/')
		await page.locator('header select').selectOption(lang)
		await expect(page.locator('html')).toHaveAttribute('lang', lang)
		await expect(page.getByTestId('theme-toggle')).toBeVisible()
		for (const width of [320, 360, 390]) {
			await page.setViewportSize({ width, height: 700 })
			const rows = await page.evaluate(
				() =>
					new Set(
						[...document.querySelectorAll('header .controls > *')].map((el) =>
							Math.round(el.getBoundingClientRect().top),
						),
					).size,
			)
			expect(rows, `${lang} at ${width}px`).toBe(1)
		}
	}
})

test('the header tooltips open on hover and focus, close with Escape and stay in the page', async ({
	page,
	isMobile,
}) => {
	await page.goto('/')
	const toggle = page.getByTestId('theme-toggle')
	const tip = page.getByTestId('tooltip').first()
	await expect(tip).toBeHidden()
	// The words are the button's own name, never announced twice.
	await expect(tip).toHaveAttribute('aria-hidden', 'true')
	await expect(tip).toHaveText((await toggle.getAttribute('aria-label')) ?? '')

	if (isMobile) {
		// A tap switches the theme and leaves no tooltip behind.
		await toggle.tap()
		await expect(tip).toBeHidden()
	} else {
		await toggle.hover()
		await expect(tip).toBeVisible()
		// The pointer can move onto it (WCAG 1.4.13).
		await tip.locator('.bubble').hover()
		await page.waitForTimeout(400)
		await expect(tip).toBeVisible()
		await page.keyboard.press('Escape')
		await expect(tip).toBeHidden()
		await page.mouse.move(5, 400)
	}

	await page.locator('header .recent').focus()
	await page.keyboard.press('Tab')
	await expect(toggle).toBeFocused()
	await expect(tip).toBeVisible()
	for (const lang of ['en', 'es', 'fr', 'de', 'pt']) {
		await page.locator('header select').selectOption(lang)
		await page.locator('header .recent').focus()
		await page.keyboard.press('Tab')
		await expect(tip).toBeVisible()
		const box = await tip.locator('.bubble').boundingBox()
		const width = await page.evaluate(() => window.innerWidth)
		expect(box?.x ?? -1, `${lang}: left edge`).toBeGreaterThanOrEqual(0)
		expect(
			(box?.x ?? 0) + (box?.width ?? 0),
			`${lang}: right edge`,
		).toBeLessThanOrEqual(width)
	}
	await page.keyboard.press('Tab')
	await expect(tip).toBeHidden()
	const picker = page.getByTestId('tooltip').nth(1)
	await expect(picker).toBeVisible()
	// The open panel says it all: its tooltip steps aside.
	await page.keyboard.press('Enter')
	await expect(page.getByTestId('theme-panel')).toBeVisible()
	await expect(picker).toBeHidden()
})

test('the tooltips never widen a signed-in phone page', async ({ page }) => {
	await page.route('**/api/v1/me', (route) =>
		route.fulfill({
			json: { authMode: 'oidc', authenticated: true, email: 'ana@example.com' },
		}),
	)
	const sideways = () =>
		page.evaluate(
			() =>
				(document.scrollingElement?.scrollWidth ?? 0) -
				document.documentElement.clientWidth,
		)
	for (const width of [320, 390, 414, 660]) {
		await page.setViewportSize({ width, height: 700 })
		await page.goto('/')
		await expect(page.locator('header .controls .px')).toBeVisible()
		for (const lang of ['en', 'es', 'fr', 'de', 'pt']) {
			await page.locator('header select').selectOption(lang)
			await expect(page.locator('html')).toHaveAttribute('lang', lang)
			await expect.poll(sideways, `${lang} ${width}px closed`).toBe(0)
			await page.locator('header .controls button.key').focus()
			await page.keyboard.press('Tab')
			const tip = page.getByTestId('tooltip').first()
			await expect(tip).toBeVisible()
			await expect.poll(sideways, `${lang} ${width}px open`).toBe(0)
			await expect
				.poll(
					async () => {
						const box = await tip.boundingBox()
						return box && box.x >= 0 && box.x + box.width <= width
					},
					{ message: `${lang} ${width}px: the bubble is inside the page` },
				)
				.toBe(true)
		}
	}
})
