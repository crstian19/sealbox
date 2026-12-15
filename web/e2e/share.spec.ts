import { expect, type Locator, type Page, test } from '@playwright/test'
import jsQR from 'jsqr'
import { chooseViews } from './forms.ts'
import { touchTap } from './touch.ts'

/**
 * The handover extras: the QR code (read back the way a camera would, with a
 * real decoder), the mailto handover and the opt-in list of manage links on
 * this device.
 */

/** raster paints the module picture the page drew on a white canvas. */
function raster(
	dim: number,
	runs: { x: number; y: number; w: number }[],
	scale = 4,
): { data: Uint8ClampedArray; size: number } {
	const size = dim * scale
	const data = new Uint8ClampedArray(size * size * 4).fill(255)
	for (const run of runs) {
		for (let y = run.y * scale; y < (run.y + 1) * scale; y++) {
			for (let x = run.x * scale; x < (run.x + run.w) * scale; x++) {
				const i = (y * size + x) * 4
				data[i] = 0
				data[i + 1] = 0
				data[i + 2] = 0
			}
		}
	}
	return { data, size }
}

/** decodeQr reads the QR code an element draws, from the SVG alone. */
async function decodeQr(svg: Locator): Promise<string> {
	const picture = await svg.evaluate((el) => {
		const dim = Number(el.getAttribute('viewBox')?.split(/\s+/)[2] ?? '0')
		const runs = [...el.querySelectorAll('rect.ink')].map((rect) => ({
			x: Number(rect.getAttribute('x')),
			y: Number(rect.getAttribute('y')),
			w: Number(rect.getAttribute('width')),
		}))
		return { dim, runs }
	})
	expect(picture.dim).toBeGreaterThan(20)
	expect(picture.runs.length).toBeGreaterThan(50)
	const { data, size } = raster(picture.dim, picture.runs)
	const code = jsQR(data, size, size, { inversionAttempts: 'dontInvert' })
	expect(code, 'the code must be readable').not.toBeNull()
	return code?.data ?? ''
}

/** create shares a secret and returns its links; remember ticks the box that
 * keeps the manage link in this browser. */
async function create(
	page: Page,
	text: string,
	opts: { views?: string; remember?: boolean } = {},
): Promise<{ link: string; key: string; manage: string }> {
	await page.goto('/')
	await page.getByLabel('Secret', { exact: true }).fill(text)
	if (opts.views) await chooseViews(page, opts.views)
	await touchTap(page.getByRole('button', { name: 'Create link' }))
	await expect(
		page.getByRole('heading', { name: 'Your link is ready' }),
	).toBeVisible()
	const link = await page.locator('#link').inputValue()
	const key = await page.locator('#key-only').inputValue()
	const manage = await page.locator('#manage').inputValue()
	if (opts.remember) {
		await touchTap(page.getByText('Remember on this device'))
		await expect(
			page.getByText('Adds the manage link to this browser'),
		).toBeVisible()
	}
	return { link, key, manage }
}

/** storedLinks reads back what the page wrote to this browser. */
function storedLinks(page: Page): Promise<string> {
	return page.evaluate(() => localStorage.getItem('sealbox.recent') ?? '')
}

test('the QR code on the created page decodes to the whole link', async ({
	page,
}) => {
	const { link } = await create(page, 'a phone handover')

	// Closed by default: no code in a screenshot nobody asked for.
	const code = page.getByTestId('qr-code')
	await expect(code).toBeHidden()
	await touchTap(page.locator('#qr-link > summary'))
	await expect(code).toBeVisible()
	await expect(
		page.getByText('The code carries the whole link, key included'),
	).toBeVisible()

	// The decoder sees the link with its key fragment, which is the point.
	expect(await decodeQr(code)).toBe(link)
})

test('the QR code opens from the keyboard alone', async ({ page }) => {
	await create(page, 'keyboard handover')
	const summary = page.locator('#qr-link > summary')
	await summary.focus()
	await expect(summary).toBeFocused()
	await page.keyboard.press('Enter')
	await expect(page.getByTestId('qr-code')).toBeVisible()
	await page.keyboard.press('Enter')
	await expect(page.getByTestId('qr-code')).toBeHidden()
})

test('the QR code on the request page decodes to the public link', async ({
	page,
}) => {
	await page.goto('/request')
	await touchTap(page.getByRole('button', { name: 'Create request' }))
	await touchTap(page.getByRole('button', { name: 'Create the links' }))
	await expect(
		page.getByRole('heading', { name: 'Your request links are ready' }),
	).toBeVisible()
	const publicLink = await page.locator('#req-public').inputValue()

	await touchTap(page.locator('#qr-public > summary'))
	expect(await decodeQr(page.getByTestId('qr-code'))).toBe(publicLink)
})

test('the email handover carries the link and the key in the body', async ({
	page,
}) => {
	const { link } = await create(page, 'by email')
	await expect(
		page.getByText('Your email provider sees this link'),
	).toBeVisible()

	const href = await page
		.getByRole('link', { name: 'Send by email' })
		.getAttribute('href')
	expect(href, 'the link is a mailto: URL').toMatch(/^mailto:\?/)
	const params = new URLSearchParams(href?.slice('mailto:?'.length) ?? '')
	expect(params.get('subject')).toBe('A secret for you')
	const body = params.get('body') ?? ''
	// The whole link, key fragment included, travels in the message.
	expect(body).toContain(link)
	expect(body.split('\n')).toContain(link)
})

test('nothing is remembered until the reader asks for it', async ({ page }) => {
	await create(page, 'not remembered')
	expect(await storedLinks(page)).toBe('')

	await page.goto('/recent')
	await expect(
		page.getByRole('heading', { name: 'Recent links on this device' }),
	).toBeVisible()
	await expect(
		page.getByText('No links saved on this device yet.'),
	).toBeVisible()
	// The page says who can see these links.
	await expect(
		page.getByText('Anyone who uses this browser can see these links'),
	).toBeVisible()
})

test('a remembered link shows its live status and manages the secret', async ({
	page,
}) => {
	test.setTimeout(60_000)
	// The share link is left behind uncopied on purpose.
	page.on('dialog', (dialog) => dialog.accept())
	const { key, manage } = await create(page, 'remembered', {
		views: '2 times',
		remember: true,
	})

	// Only the manage link is stored: never the link to the secret, never the
	// key that opens it.
	const stored = await storedLinks(page)
	expect(stored).toContain('/manage#1.')
	expect(stored).not.toContain(key)
	const rows = JSON.parse(stored) as Record<string, unknown>[]
	expect(Object.keys(rows[0] ?? {}).sort()).toEqual([
		'created_at',
		'expires_at',
		'manage_link',
		'views',
	])
	expect(rows[0]?.manage_link).toBe(manage)

	// The header leads to the list, which knows the live state.
	await touchTap(page.getByTestId('recent-link'))
	await expect(
		page.getByRole('heading', { name: 'Recent links on this device' }),
	).toBeVisible()
	await expect(page.getByText('Not opened yet')).toBeVisible()

	// The row opens the manage page, with the token its link carries.
	await touchTap(page.getByRole('link', { name: 'Manage' }))
	await expect(
		page.getByRole('heading', { name: 'Secret status' }),
	).toBeVisible()
	await page.goBack()
	await expect(page.getByText('Not opened yet')).toBeVisible()

	// Removing the row forgets it here and leaves the secret alone.
	await touchTap(page.getByRole('button', { name: 'Remove' }))
	await expect(
		page.getByText('No links saved on this device yet.'),
	).toBeVisible()
	expect(await storedLinks(page)).toBe('')
})

test('clearing the list forgets every link on this device', async ({
	page,
}) => {
	test.setTimeout(60_000)
	// The share link is left behind uncopied on purpose.
	page.on('dialog', (dialog) => dialog.accept())
	await create(page, 'first remembered', { remember: true })
	await touchTap(page.getByRole('button', { name: 'Share another secret' }))
	await expect(
		page.getByRole('heading', { name: 'Share a secret' }),
	).toBeVisible()
	await create(page, 'second remembered', { remember: true })

	await page.goto('/recent')
	await expect(page.getByRole('listitem')).toHaveCount(2)
	await touchTap(page.getByRole('button', { name: 'Clear the list' }))
	await expect(
		page.getByText('No links saved on this device yet.'),
	).toBeVisible()
	expect(await storedLinks(page)).toBe('')
})
