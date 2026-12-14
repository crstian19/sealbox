import { expect, type Page, test } from './fixtures.ts'

// The two theme styles: Neutral is the default (plain white or
// near-black surfaces, the seed only as the accent) and Material tints the
// whole interface from the seed. These tests drive the real picker on the
// unbranded terminal instance and read the painted tokens.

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

/** applied waits for the palette to land on <html>. */
async function applied(page: Page): Promise<void> {
	await expect.poll(() => token(page, '--theme-seed')).toMatch(/^#[0-9a-f]{6}$/)
}

/** openPanel opens the theme picker and returns the panel. */
async function openPanel(page: Page) {
	const panel = page.getByTestId('theme-panel')
	if (!(await panel.isVisible())) {
		await page.getByTestId('theme-picker').click()
		await expect(panel).toBeVisible()
	}
	await expect(page.getByTestId('theme-preset-blue')).toBeAttached()
	return panel
}

/** chooseStyle picks Neutral or Material in the Style segmented control. */
async function chooseStyle(page: Page, style: 'Neutral' | 'Material') {
	const panel = await openPanel(page)
	const control = panel.getByRole('radiogroup', { name: 'Style' })
	await expect(control).toBeVisible()
	const radio = control.getByRole('radio', { name: style, exact: true })
	await radio.click()
}

/** paintedColours returns the resolved accent, the primary key fill and the
 * flipper fill, all in the rgb() form the browser serialises. */
async function paintedColours(page: Page): Promise<{
	accent: string
	button: string
	buttonText: string
	flipper: string
	primary: string
}> {
	return page.evaluate(() => {
		const probe = document.createElement('span')
		probe.style.color = 'var(--color-primary)'
		document.body.append(probe)
		const primary = getComputedStyle(probe).color
		probe.remove()
		const button = [...document.querySelectorAll('button')].find((el) =>
			el.textContent?.includes('Create link'),
		)
		const flipper = document.querySelector(
			'header a.brand svg [data-part="flipper"]',
		)
		return {
			accent: getComputedStyle(document.documentElement)
				.getPropertyValue('--aurora-accent')
				.trim(),
			button: button ? getComputedStyle(button).backgroundColor : '',
			buttonText: button ? getComputedStyle(button).color : '',
			flipper: flipper ? getComputedStyle(flipper).fill : '',
			primary,
		}
	})
}

/** isGreenDominant reports whether a hex colour reads as lime/green. */
function isGreenDominant(hex: string): boolean {
	const [r, g, b] = [1, 3, 5].map((i) =>
		Number.parseInt(hex.slice(i, i + 2), 16),
	)
	return (g ?? 0) > (r ?? 0) && (r ?? 0) > (b ?? 0)
}

test('defaults to Neutral with white surfaces in light and near-black in dark', async ({
	page,
}) => {
	await page.goto('/')
	await applied(page)

	// Light: white cards, near-white page, near-black text, neutral borders.
	expect(await token(page, '--surface')).toBe('#ffffff')
	expect(await token(page, '--bg')).toBe('#f7f7f7')
	expect(await token(page, '--text')).toBe('#111111')
	expect(await token(page, '--control-border')).toBe('#757575')

	// The lime seed is the accent only: the primary key, the flipper and the
	// selected-state token share it, and it carries near-black text.
	await page.getByLabel('Secret', { exact: true }).fill('style check')
	const light = await paintedColours(page)
	expect(isGreenDominant(light.accent), `accent ${light.accent} is lime`).toBe(
		true,
	)
	expect(light.flipper).toBe(light.primary)
	await expect
		.poll(async () => (await paintedColours(page)).button)
		.toBe(light.primary)
	expect((await paintedColours(page)).buttonText).toBe('rgb(17, 17, 17)')
	expect(await token(page, '--selection-ring')).toBe(light.accent)

	// Dark: near-black surfaces, near-white text, the same lime accent.
	await openPanel(page)
	await page.getByRole('radio', { name: 'Dark', exact: true }).click()
	await expect
		.poll(() =>
			page.evaluate(
				() => getComputedStyle(document.documentElement).colorScheme,
			),
		)
		.toBe('dark')
	expect(await token(page, '--surface')).toBe('#111111')
	expect(await token(page, '--bg')).toBe('#0a0a0a')
	expect(await token(page, '--text')).toBe('#f5f5f5')
	const dark = await paintedColours(page)
	expect(isGreenDominant(dark.accent)).toBe(true)
	expect(dark.flipper).toBe(dark.primary)
	await expect
		.poll(async () => (await paintedColours(page)).button)
		.toBe(dark.primary)
	expect((await paintedColours(page)).buttonText).toBe('rgb(17, 17, 17)')
})

test('switching to Material tints the surface and survives a reload', async ({
	page,
}) => {
	await page.goto('/')
	await applied(page)
	expect(await token(page, '--bg')).toBe('#f7f7f7')
	expect(await token(page, '--surface-sunken')).toBe('#f0f0f0')

	await chooseStyle(page, 'Material')
	// Material generates the whole palette from the terminal seed: the page
	// and the sunken fill pick up the green tint.
	await expect.poll(() => token(page, '--bg')).not.toBe('#f7f7f7')
	const materialBg = await token(page, '--bg')
	expect(materialBg, 'the material page is tinted').not.toBe('#ffffff')
	expect(await token(page, '--surface-sunken')).not.toBe('#f0f0f0')
	expect(await token(page, '--color-primary')).toBe('#486800')

	// The chosen style is stored with the rest of the choice.
	expect(
		await page.evaluate(() => localStorage.getItem('sealbox.theme')),
	).toContain('"style":"material"')
	await page.reload()
	await applied(page)
	await expect.poll(() => token(page, '--bg')).toBe(materialBg)

	// The Style control shows the stored choice.
	const panel = await openPanel(page)
	const control = panel.getByRole('radiogroup', { name: 'Style' })
	await expect(
		control.getByRole('radio', { name: 'Material', exact: true }),
	).toHaveAttribute('aria-checked', 'true')
})

test('presets and custom colours work in both styles', async ({ page }) => {
	await page.goto('/')
	await applied(page)
	const neutralSurface = await token(page, '--surface')
	const neutralBg = await token(page, '--bg')
	const neutralAccent = await token(page, '--aurora-accent')
	await openPanel(page)
	await expect(
		page
			.getByRole('radiogroup', { name: 'Style' })
			.getByRole('radio', { name: 'Neutral', exact: true }),
	).toHaveAttribute('aria-checked', 'true')

	// In Neutral a preset changes the accent and leaves the neutrals alone.
	await page.getByTestId('theme-preset-lacre').click()
	await expect
		.poll(() => token(page, '--aurora-accent'))
		.not.toBe(neutralAccent)
	expect(await token(page, '--surface')).toBe(neutralSurface)
	expect(await token(page, '--bg')).toBe(neutralBg)
	expect(await token(page, '--surface-sunken')).toBe('#f0f0f0')

	// A custom colour works the same way.
	const lacreAccent = await token(page, '--aurora-accent')
	await page.getByTestId('theme-custom').fill('#2e7d32')
	await expect.poll(() => token(page, '--theme-seed')).toBe('#2e7d32')
	await expect.poll(() => token(page, '--aurora-accent')).not.toBe(lacreAccent)
	expect(await token(page, '--surface')).toBe(neutralSurface)
	expect(await token(page, '--bg')).toBe(neutralBg)

	// In Material the same swatch and the custom colour tint the surfaces.
	await chooseStyle(page, 'Material')
	await expect.poll(() => token(page, '--bg')).not.toBe(neutralBg)
	const materialAccent = await token(page, '--aurora-accent')
	await page.getByTestId('theme-preset-blue').click()
	await expect.poll(() => token(page, '--theme-seed')).toBe('#0b57d0')
	await expect
		.poll(() => token(page, '--aurora-accent'))
		.not.toBe(materialAccent)
	expect(await token(page, '--surface-sunken')).not.toBe('#f0f0f0')
	await page.getByTestId('theme-custom').fill('#e11d48')
	await expect.poll(() => token(page, '--theme-seed')).toBe('#e11d48')
	expect(await token(page, '--bg')).not.toBe(neutralBg)
})
