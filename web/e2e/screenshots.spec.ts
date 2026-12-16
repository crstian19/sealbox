import { mkdirSync } from 'node:fs'
import { devices } from '@playwright/test'
import { expect, type Page, test } from './fixtures.ts'
import { chooseViews } from './forms.ts'
import { touchTap } from './touch.ts'

/**
 * Capture the daisyUI pages for visual review: light and dark, desktop
 * 1280x800, a Pixel 7 and a 320px phone. Skipped unless SEALBOX_SCREENSHOTS=1, so CI never
 * runs it. Run it with:
 *
 *   SEALBOX_SCREENSHOTS=1 bunx playwright test screenshots.spec.ts
 *
 * The shots land in test-results/daisy/ (gitignored).
 */
const OUT = 'test-results/daisy'

async function shot(
	page: Page,
	name: string,
	device: string,
	scheme: string,
): Promise<void> {
	// Fonts and the entry springs settle before the capture, or the shot
	// catches a card mid-flight.
	await page.evaluate(() => document.fonts.ready.then(() => true))
	await page.waitForTimeout(650)
	expect(
		await page.evaluate(
			() => (document.scrollingElement?.scrollWidth ?? 0) <= window.innerWidth,
		),
	).toBe(true)
	await page.screenshot({
		path: `${OUT}/${name}-${scheme}-${device}.png`,
		fullPage: true,
	})
}

test('daisyUI page screenshots', async ({ browser, csp }) => {
	// Four context walks through whole create/reveal/delete flows: the
	// default 30 s budget does not cover them.
	test.setTimeout(180_000)
	test.skip(
		process.env.SEALBOX_SCREENSHOTS !== '1',
		'screenshots run only with SEALBOX_SCREENSHOTS=1',
	)
	// The test creates both devices itself, so one project is enough.
	test.skip(
		test.info().project.name !== 'chromium',
		'screenshots capture every device from the chromium project',
	)
	mkdirSync(OUT, { recursive: true })

	const devicesUnderTest = [
		{ name: 'desktop', options: { viewport: { width: 1280, height: 800 } } },
		{ name: 'mobile', options: { ...devices['Pixel 7'] } },
		{ name: 'small', options: { viewport: { width: 320, height: 800 } } },
	]

	for (const device of devicesUnderTest) {
		for (const scheme of ['light', 'dark'] as const) {
			const context = await csp.context(browser, {
				...device.options,
				colorScheme: scheme,
			})
			const page = await context.newPage()

			// Home: the create form with the aurora Select, the segmented
			// views row and the password switch.
			await page.goto('/')
			await expect(
				page.getByRole('heading', { name: 'Share a secret' }),
			).toBeVisible()
			await shot(page, 'home', device.name, scheme)

			// Created link: the ready card with the copy fields. Two views so
			// the reveal below leaves the secret burnable from manage.
			await page
				.getByLabel('Secret', { exact: true })
				.fill('Meet me at the old mill at nine. Bring the small key.')
			await chooseViews(page, '2 times')
			await touchTap(page.getByRole('button', { name: 'Create link' }))
			await expect(
				page.getByRole('heading', { name: 'Your link is ready' }),
			).toBeVisible()
			await shot(page, 'created', device.name, scheme)
			const link = await page.locator('#link').inputValue()
			const manage = await page.locator('#manage').inputValue()

			// Reveal, before and after.
			await page.goto(link)
			await expect(
				page.getByRole('button', { name: 'Reveal secret' }),
			).toBeVisible()
			await shot(page, 'reveal-before', device.name, scheme)
			await touchTap(page.getByRole('button', { name: 'Reveal secret' }))
			await expect(page.locator('.secret-box .real')).toBeVisible()
			await shot(page, 'reveal-after', device.name, scheme)

			// Manage page with the confirm sheet open: the sheet slid in and
			// the hold key took the focus.
			await page.goto(manage)
			await expect(page.getByText('1 / 2')).toBeVisible()
			await touchTap(page.getByRole('button', { name: 'Delete secret now' }))
			await expect(page.getByRole('dialog')).toBeVisible()
			await page.waitForTimeout(700)
			await shot(page, 'manage-sheet', device.name, scheme)

			// Request page: the create-request form.
			await page.goto('/request')
			await expect(
				page.getByRole('heading', { name: 'Request a secret' }),
			).toBeVisible()
			await shot(page, 'request', device.name, scheme)

			// Respond page: create a request, then open its public link.
			await touchTap(page.getByRole('button', { name: 'Create request' }))
			await expect(
				page.getByRole('heading', {
					name: 'How long should the request stay open?',
				}),
			).toBeVisible()
			await touchTap(page.getByRole('button', { name: 'Create the links' }))
			await expect(
				page.getByRole('heading', {
					name: 'Your request links are ready',
				}),
			).toBeVisible()
			const publicLink = await page.locator('#req-public').inputValue()
			const privateLink = await page.locator('#req-private').inputValue()
			await page.goto(publicLink)
			await expect(
				page.getByRole('heading', {
					name: 'Someone asked you for a secret',
				}),
			).toBeVisible()
			await shot(page, 'respond', device.name, scheme)

			// Open answer page: answer through the public link, then open
			// the private link, still before the reveal.
			await page
				.getByLabel('Secret', { exact: true })
				.fill('The answer lives in the note under the pot.')
			await touchTap(page.getByRole('button', { name: 'Send response' }))
			await expect(page.getByRole('heading', { name: 'Sent' })).toBeVisible()
			await page.goto(privateLink)
			await expect(
				page.getByRole('button', { name: 'See if there is an answer' }),
			).toBeVisible()
			await shot(page, 'open-answer', device.name, scheme)

			// Delete directly from the created page and verify its terminal state.
			await page.goto('/')
			await page.getByLabel('Secret', { exact: true }).fill('Delete me now.')
			await touchTap(page.getByRole('button', { name: 'Create link' }))
			const deletedLink = await page.locator('#link').inputValue()
			await touchTap(page.getByRole('button', { name: 'Delete secret now' }))
			const hold = page.getByRole('button', {
				name: /Hold to delete permanently/,
			})
			await expect(hold).toBeFocused()
			await page.keyboard.down('Space')
			await page.waitForTimeout(2200)
			await page.keyboard.up('Space')
			await expect(
				page.getByRole('heading', { name: 'The secret has been deleted.' }),
			).toBeVisible()
			await shot(page, 'created-deleted', device.name, scheme)
			await page.goto(deletedLink)
			await expect(
				page.getByRole('heading', { name: 'This secret is not available' }),
			).toBeVisible()
			await shot(page, 'secret-gone', device.name, scheme)

			await context.close()
		}
	}
})
