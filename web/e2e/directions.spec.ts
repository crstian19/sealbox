import { mkdirSync } from 'node:fs'
import { expect, type Page, test } from '@playwright/test'
import { chooseViews } from './forms.ts'
import { touchTap } from './touch.ts'

/**
 * Screenshots of the three visual directions (web/src/lib/directions).
 *
 * Skipped unless SEALBOX_SCREENSHOTS=1, so CI never runs it. The directions
 * only apply in a development build, so this file runs under its own config,
 * which puts Vite's dev server in front of the Go binary:
 *
 *   SEALBOX_SCREENSHOTS=1 bunx playwright test --config=playwright.directions.config.ts
 *
 * Each direction gets its three screens (home, created, reveal before and
 * after revealing) at 1280 and 390 px, light and dark, in
 * /tmp/sealbox/directions/<a|b|c>/.
 */
const OUT =
	process.env.SEALBOX_DIRECTIONS_OUT ??
	'/tmp/sealbox/directions'

const DIRECTIONS = ['a', 'b', 'c'] as const
const SCHEMES = ['light', 'dark'] as const
const DEVICES = [
	{ name: 'desktop', viewport: { width: 1280, height: 800 } },
	{ name: 'mobile', viewport: { width: 390, height: 844 } },
] as const

/** withDirection points an existing link at one direction without losing
 * its key fragment. */
function withDirection(url: string, direction: string): string {
	const target = new URL(url)
	target.searchParams.set('direction', direction)
	return target.toString()
}

/** shot waits for the fonts and the entry animation, checks the page fits,
 * then captures the whole page. */
async function shot(page: Page, path: string): Promise<void> {
	await page.evaluate(() => document.fonts.ready.then(() => true))
	await page.waitForTimeout(500)
	expect(
		await page.evaluate(
			() => (document.scrollingElement?.scrollWidth ?? 0) <= window.innerWidth,
		),
		`${path} has no horizontal overflow`,
	).toBe(true)
	await page.screenshot({ path, fullPage: true })
}

test.use({ viewport: { width: 1280, height: 800 } })

test('one screenshot set per direction and scheme', async ({ browser }) => {
	// Nine walks (three directions, two schemes, and the devices inside
	// each) through three screens: the default budget does not cover them.
	test.setTimeout(420_000)
	test.skip(
		process.env.SEALBOX_SCREENSHOTS !== '1',
		'screenshots run only with SEALBOX_SCREENSHOTS=1',
	)

	for (const direction of DIRECTIONS) {
		const dir = `${OUT}/${direction}`
		mkdirSync(dir, { recursive: true })

		for (const scheme of SCHEMES) {
			for (const device of DEVICES) {
				const context = await browser.newContext({
					viewport: device.viewport,
					colorScheme: scheme,
					deviceScaleFactor: 1,
				})
				const page = await context.newPage()
				const name = (screen: string) =>
					`${dir}/${screen}-${scheme}-${device.name}.png`

				// Home: the share form, with the direction applied.
				await page.goto(`/?direction=${direction}`)
				await expect(
					page.getByRole('heading', { name: 'Share a secret' }),
				).toBeVisible()
				await shot(page, name('home'))

				// Created: two views, so the reveal below still leaves the
				// secret burnable from the manage page.
				await page
					.getByLabel('Secret', { exact: true })
					.fill('Meet me at the old mill at nine. Bring the small key.')
				await chooseViews(page, '2 times')
				await touchTap(page.getByRole('button', { name: 'Create link' }))
				await expect(
					page.getByRole('heading', { name: 'Your link is ready' }),
				).toBeVisible()
				await shot(page, name('created'))
				const link = await page.locator('#link').inputValue()

				// Reveal, before and after.
				await page.goto(withDirection(link, direction))
				await expect(
					page.getByRole('button', { name: 'Reveal secret' }),
				).toBeVisible()
				await shot(page, name('reveal-before'))
				await touchTap(page.getByRole('button', { name: 'Reveal secret' }))
				await expect(page.locator('#secret-text')).toBeVisible()
				await shot(page, name('reveal-after'))

				await context.close()
			}
		}
	}
})

/** painted reads what the page actually paints: the page background, the
 * wash or glow over it, and the hairline of the card. */
function painted(page: Page): Promise<string> {
	return page.evaluate(() => {
		const html = getComputedStyle(document.documentElement)
		const card = document.querySelector('.card')
		const border = card ? getComputedStyle(card).borderColor : ''
		return [html.backgroundColor, html.backgroundImage, border].join('|')
	})
}

/** seededTheme stores a theme choice the way the picker does and reloads, so
 * the palette is painted from that seed before the first frame. */
async function seededTheme(
	page: Page,
	direction: string,
	seed: string,
): Promise<void> {
	await page.goto(`/?direction=${direction}`)
	await page.evaluate(
		(value) => localStorage.setItem('sealbox.theme', value),
		JSON.stringify({ seed, mode: 'light' }),
	)
	await page.reload()
	await expect
		.poll(() =>
			page.evaluate(() =>
				getComputedStyle(document.documentElement)
					.getPropertyValue('--theme-seed')
					.trim(),
			),
		)
		.toBe(seed.toLowerCase())
}

test('every direction paints with the theme palette', async ({ page }) => {
	test.setTimeout(120_000)
	test.skip(
		process.env.SEALBOX_SCREENSHOTS !== '1',
		'screenshots run only with SEALBOX_SCREENSHOTS=1',
	)

	for (const direction of DIRECTIONS) {
		await seededTheme(page, direction, '#2e7d32')
		const green = await painted(page)
		const greenAccent = await page.evaluate(() =>
			getComputedStyle(document.documentElement)
				.getPropertyValue('--aurora-accent')
				.trim(),
		)

		await seededTheme(page, direction, '#7b1fa2')
		const purple = await painted(page)
		const purpleAccent = await page.evaluate(() =>
			getComputedStyle(document.documentElement)
				.getPropertyValue('--aurora-accent')
				.trim(),
		)

		expect(greenAccent, `${direction} follows the theme accent`).not.toBe(
			purpleAccent,
		)
		expect(
			green,
			`direction ${direction} repaints when the theme seed changes`,
		).not.toBe(purple)
	}
})
