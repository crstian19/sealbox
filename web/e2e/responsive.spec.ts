import { expect, type Page, test } from './fixtures.ts'
import { touchTap } from './touch.ts'

const WIDTHS = [320, 360, 390, 768, 1280]

/** settle waits for the page's finite animations (the card settling in) so a
 * tap never aims at an element that is still moving. */
async function settle(page: Page): Promise<void> {
	await page.evaluate(async () => {
		const finite = document.getAnimations().filter((a) => {
			const timing = a.effect?.getComputedTiming()
			return (
				timing !== undefined &&
				Number.isFinite(timing.endTime ?? Number.POSITIVE_INFINITY)
			)
		})
		await Promise.all(finite.map((a) => a.finished.catch(() => undefined)))
	})
}

/** Exercise every reachable page at all required widths. */
async function checkWidths(page: Page, pageName: string): Promise<void> {
	const original = page.viewportSize() ?? { width: 1280, height: 800 }
	for (const width of WIDTHS) {
		await page.setViewportSize({ width, height: 800 })
		const fits = await page.evaluate(
			() => (document.scrollingElement?.scrollWidth ?? 0) <= window.innerWidth,
		)
		expect(fits, `${pageName} has no horizontal overflow at ${width}px`).toBe(
			true,
		)
	}
	await page.setViewportSize(original)
	await settle(page)
}

test('the create form fits a desktop viewport and a phone without overflow', async ({
	page,
}) => {
	test.skip(
		test.info().project.name !== 'chromium',
		'one viewport check covers both sizes',
	)

	// A desktop viewport: the primary action must be on screen without scrolling.
	await page.setViewportSize({ width: 1440, height: 900 })
	await page.goto('/')
	await expect(
		page.getByRole('heading', { name: 'Share a secret' }),
	).toBeVisible()
	const create = page.getByRole('button', { name: 'Create link' })
	await expect(create).toBeVisible()
	const box = await create.boundingBox()
	expect(box, 'the create key has a box').not.toBeNull()
	expect(
		(box?.y ?? 0) + (box?.height ?? 0),
		'the create key is inside the 900 px viewport',
	).toBeLessThanOrEqual(900)

	// A phone viewport: the card alone is the page, with no sideways scroll.
	await page.setViewportSize({ width: 390, height: 844 })
	await page.goto('/')
	await expect(
		page.getByRole('heading', { name: 'Share a secret' }),
	).toBeVisible()
	const overflow = await page.evaluate(
		() => (document.scrollingElement?.scrollWidth ?? 0) - window.innerWidth,
	)
	expect(overflow, 'no horizontal overflow at 390 px').toBeLessThanOrEqual(0)
})

test('the create form with the password field and generator open fits 320 px', async ({
	page,
}) => {
	test.skip(
		test.info().project.name !== 'chromium',
		'one viewport check covers both sizes',
	)
	await page.setViewportSize({ width: 320, height: 800 })
	await page.goto('/')
	await expect(
		page.getByRole('heading', { name: 'Share a secret' }),
	).toBeVisible()
	await touchTap(page.locator('.password-toggle input'))
	await page.getByLabel('Password', { exact: true }).fill('Abcdef123!')
	await expect(page.locator('.pw')).toBeVisible()
	await touchTap(page.getByRole('button', { name: /^Value type/ }))
	await expect(page.getByRole('listbox')).toBeVisible()
	const overflow = await page.evaluate(
		() => (document.scrollingElement?.scrollWidth ?? 0) - window.innerWidth,
	)
	expect(overflow, 'no horizontal overflow at 320 px').toBeLessThanOrEqual(0)
})

test('the create form keeps the same order at every width', async ({
	page,
}) => {
	test.skip(
		test.info().project.name !== 'chromium',
		'one order check covers every width',
	)

	const sections = [
		'#create-title',
		'#secret',
		'.generator',
		'#attach-label',
		'.options',
		'[data-testid="create-submit"]',
		'.instead',
	]

	for (const viewport of [
		{ width: 1440, height: 900 },
		{ width: 768, height: 1024 },
		{ width: 390, height: 844 },
	]) {
		await page.setViewportSize(viewport)
		await page.goto('/')
		await expect(
			page.getByRole('heading', { name: 'Share a secret' }),
		).toBeVisible()
		await expect(page.getByRole('button', { name: 'Add files' })).toBeVisible()

		const result = await page.evaluate((selectors) => {
			const top = (sel: string) => {
				const el = document.querySelector(sel)
				if (!el) return null
				return el.getBoundingClientRect()
			}
			const sections = selectors.map((sel) => {
				const box = top(sel)
				return box ? { sel, top: box.top } : { sel, top: -1 }
			})
			const optionRects = [...document.querySelectorAll('.options > *')].map(
				(el) => {
					const box = el.getBoundingClientRect()
					return {
						// Bottom first: flex-end lines share a bottom, then reading
						// left to right tells the wrapped rows apart.
						key: Math.round(box.bottom) * 10_000 + Math.round(box.left),
					}
				},
			)
			return { sections, optionKeys: optionRects.map((o) => o.key) }
		}, sections)

		for (let i = 0; i < result.sections.length; i++) {
			const current = result.sections[i]
			expect(current?.top, `${current?.sel} has a box`).toBeGreaterThanOrEqual(
				0,
			)
			if (i > 0) {
				const previous = result.sections[i - 1]
				expect(
					current?.top ?? 0,
					`${current?.sel} stays after ${previous?.sel} at ${viewport.width}px`,
				).toBeGreaterThanOrEqual(previous?.top ?? 0)
			}
		}
		const sorted = [...result.optionKeys].sort((a, b) => a - b)
		expect(
			result.optionKeys,
			`the options keep expiry, views, password order at ${viewport.width}px`,
		).toEqual(sorted)
	}
})

test('the Create key closes the form across the card and keeps the brand fill to itself', async ({
	page,
}) => {
	test.skip(
		test.info().project.name !== 'chromium',
		'one viewport walk covers every width',
	)
	await page.goto('/')
	const key = page.locator('[data-testid="create-submit"] button.key')
	await expect(key).toBeDisabled()
	await page.getByLabel('Secret', { exact: true }).fill('wide key')
	await expect(key).toBeEnabled()
	for (const width of [320, 390, 768, 1440]) {
		await page.setViewportSize({ width, height: 900 })
		// 10px is the tray's own inset, 5px on each side.
		await expect
			.poll(
				() =>
					key.evaluate((el) => {
						const field = document.querySelector('#secret')
						return Math.round(
							(field?.getBoundingClientRect().width ?? 0) -
								el.getBoundingClientRect().width,
						)
					}),
				{ message: `the key is as wide as the secret field at ${width}px` },
			)
			.toBe(10)
	}
	const fill = (selector: string) =>
		page
			.locator(selector)
			.evaluate((el) => getComputedStyle(el).backgroundColor)
	await expect
		.poll(() => fill('.options .ind'), {
			message: 'a chosen option does not wear the fill of the main action',
		})
		.not.toBe(await fill('[data-testid="create-submit"] button.key'))
})

test('the main key spans the card on the reveal, key and request pages', async ({
	page,
}) => {
	const inset = (id: string) =>
		page.locator(`[data-testid="${id}"]`).evaluate((wrap) => {
			const key = wrap.querySelector('button.key')
			return Math.round(
				wrap.getBoundingClientRect().width -
					(key?.getBoundingClientRect().width ?? 0),
			)
		})
	const id = 'A'.repeat(22)
	await page.goto(`/s/${id}`)
	await expect(page.getByTestId('key-submit')).toBeVisible()
	await expect.poll(() => inset('key-submit')).toBe(10)
	await page.goto('/request')
	await expect(page.getByTestId('request-submit')).toBeVisible()
	await expect.poll(() => inset('request-submit')).toBe(10)
	await page.goto('/')
	await page.getByLabel('Secret', { exact: true }).fill('wide reveal')
	await touchTap(page.getByRole('button', { name: 'Create link' }))
	const link = await page.locator('#link').inputValue()
	page.on('dialog', (dialog) => dialog.accept())
	await page.goto(link)
	await expect(page.getByTestId('reveal-submit')).toBeVisible()
	await expect.poll(() => inset('reveal-submit')).toBe(10)
})

test('all pages fit 320, 360, 390, 768 and 1280 pixels', async ({ page }) => {
	test.setTimeout(120_000)
	test.skip(
		test.info().project.name !== 'chromium',
		'one viewport walk covers every width',
	)

	await page.goto('/')
	await expect(
		page.getByRole('heading', { name: 'Share a secret' }),
	).toBeVisible()
	await checkWidths(page, 'create')

	await page.getByLabel('Secret', { exact: true }).fill('responsive secret')
	await touchTap(page.getByRole('button', { name: 'Create link' }))
	await expect(
		page.getByRole('heading', { name: 'Your link is ready' }),
	).toBeVisible()
	const link = await page.locator('#link').inputValue()
	const manage = await page.locator('#manage').inputValue()
	await checkWidths(page, 'created')

	await page.goto(link)
	await expect(
		page.getByRole('button', { name: 'Reveal secret' }),
	).toBeVisible()
	await checkWidths(page, 'reveal')
	await touchTap(page.getByRole('button', { name: 'Reveal secret' }))
	await expect(page.locator('.secret-box .real')).toBeVisible()
	await checkWidths(page, 'revealed')

	await page.goto(link)
	await expect(
		page.getByRole('heading', { name: 'This secret is not available' }),
	).toBeVisible()
	await checkWidths(page, 'secret unavailable')

	await page.goto(manage)
	await expect(
		page.getByRole('heading', { name: 'Secret status' }),
	).toBeVisible()
	await checkWidths(page, 'manage')

	await page.goto('/request')
	await expect(
		page.getByRole('heading', { name: 'Request a secret' }),
	).toBeVisible()
	await checkWidths(page, 'request')
	await touchTap(page.getByRole('button', { name: 'Create request' }))
	await expect(
		page.getByRole('heading', {
			name: 'How long should the request stay open?',
		}),
	).toBeVisible()
	await checkWidths(page, 'request expiry')
	await touchTap(page.getByRole('button', { name: 'Create the links' }))
	await expect(
		page.getByRole('heading', { name: 'Your request links are ready' }),
	).toBeVisible()
	const publicLink = await page.locator('#req-public').inputValue()
	const privateLink = await page.locator('#req-private').inputValue()
	await checkWidths(page, 'request links')

	await page.goto(publicLink)
	await expect(
		page.getByRole('heading', { name: 'Someone asked you for a secret' }),
	).toBeVisible()
	await checkWidths(page, 'respond')
	await page.getByLabel('Secret', { exact: true }).fill('responsive answer')
	await touchTap(page.getByRole('button', { name: 'Send response' }))
	await expect(page.getByRole('heading', { name: 'Sent' })).toBeVisible()
	await checkWidths(page, 'response sent')

	await page.goto(privateLink)
	await expect(
		page.getByRole('button', { name: 'Open the answer' }),
	).toBeVisible()
	await checkWidths(page, 'open answer')
	await touchTap(page.getByRole('button', { name: 'Open the answer' }))
	await expect(page.locator('.answer-box .real')).toBeVisible()
	await checkWidths(page, 'answer revealed')

	await page.goto('/')
	await page.getByLabel('Secret', { exact: true }).fill('delete responsively')
	await touchTap(page.getByRole('button', { name: 'Create link' }))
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
	await checkWidths(page, 'created deleted')

	await page.goto('/')
	await page.getByLabel('Secret', { exact: true }).fill('remember responsively')
	await touchTap(page.getByRole('button', { name: 'Create link' }))
	await expect(
		page.getByRole('heading', { name: 'Your link is ready' }),
	).toBeVisible()
	// The QR code is a square image beside the fields: open it, so a narrow
	// card has to hold the widest thing this page can show.
	await touchTap(page.locator('#qr-link > summary'))
	await expect(page.getByTestId('qr-code')).toBeVisible()
	await checkWidths(page, 'created with the QR code open')

	await touchTap(page.getByText('Remember on this device'))
	await page.goto('/recent')
	await expect(
		page.getByRole('heading', { name: 'Recent links on this device' }),
	).toBeVisible()
	await expect(page.getByText('Not opened yet')).toBeVisible()
	await checkWidths(page, 'recent')

	await page.goto('/')
	await page.getByLabel('Language').selectOption('es')
	await expect(
		page.getByRole('heading', { name: 'Comparte un secreto' }),
	).toBeVisible()
	await checkWidths(page, 'Spanish create')
})

test('changing the language does not make the form jump on a phone', async ({
	page,
	isMobile,
}) => {
	test.skip(!isMobile, 'a wide screen has room for the generator in one row')
	for (const lang of ['pt', 'de', 'fr', 'es']) {
		await page.goto('/')
		await page.locator('header select').selectOption(lang)
		await expect(page.locator('html')).toHaveAttribute('lang', lang)
		// The keys spring to the width of their new label for about half a
		// second: the options under them must not move meanwhile.
		const tops = await page.locator('.options').evaluate(async (el) => {
			const seen = new Set<number>()
			const end = performance.now() + 1200
			await new Promise(requestAnimationFrame)
			while (performance.now() < end) {
				seen.add(Math.round(el.getBoundingClientRect().top + scrollY))
				await new Promise(requestAnimationFrame)
			}
			return [...seen]
		})
		expect(
			Math.max(...tops) - Math.min(...tops),
			`${lang}: ${tops}`,
		).toBeLessThan(8)
	}
})
