import type { Page } from '@playwright/test'
import { expect, test } from './fixtures.ts'
import { createRequest, createSecret } from './forms.ts'
import { touchTap } from './touch.ts'

/** Small things that moved, sat apart or said less than another page. */

async function box(page: Page, selector: string) {
	const b = await page.locator(selector).first().boundingBox()
	if (!b) throw new Error(`no box for ${selector}`)
	return b
}

test('opening the QR code leaves the email link where it was', async ({
	page,
}) => {
	await page.setViewportSize({ width: 1280, height: 800 })
	await createSecret(page, 'qr row')
	// Wait for the card's entrance animation to finish: a half-settled scale
	// would move the row between the two measurements.
	await page.evaluate(async () => {
		const finite = document.getAnimations().filter((a) => {
			const end = a.effect?.getComputedTiming().endTime
			return end !== undefined && Number.isFinite(end)
		})
		await Promise.all(finite.map((a) => a.finished.catch(() => undefined)))
	})
	const mail = '.share a.cta'
	const before = await box(page, mail)
	const row = await box(page, '#qr-link > summary')
	// Closed, the two controls share one line.
	expect(
		Math.abs(before.y + before.height / 2 - (row.y + row.height / 2)),
	).toBeLessThan(2)
	await page.locator('#qr-link > summary').click()
	await expect(page.getByTestId('qr-code')).toBeVisible()
	expect(Math.abs((await box(page, mail)).y - before.y)).toBeLessThan(2)
})

test('the shortcut sits under the send key on a wide screen', async ({
	page,
}) => {
	test.skip(test.info().project.name === 'mobile', 'hidden without a keyboard')
	const { publicLink } = await createRequest(page)
	await page.setViewportSize({ width: 1280, height: 800 })
	await page.goto(publicLink)
	await expect(page.locator('#respond-shortcut')).toHaveCSS(
		'text-align',
		'left',
	)
	await page.setViewportSize({ width: 390, height: 800 })
	await expect(page.locator('#respond-shortcut')).toHaveCSS(
		'text-align',
		'center',
	)
})

test('recent says what the manage page says, and keeps the focus', async ({
	page,
}) => {
	test.slow()
	const read = await createSecret(page, 'read me')
	await touchTap(page.getByRole('checkbox', { name: 'Remember' }))
	await createSecret(page, 'keep me')
	await touchTap(page.getByRole('checkbox', { name: 'Remember' }))
	await page.goto(read.link)
	await touchTap(page.getByRole('button', { name: 'Reveal secret' }))
	await expect(
		page.getByRole('heading', { name: 'Here is your secret' }),
	).toBeVisible()

	await page.goto('/recent')
	await expect(page.getByText('Opened · deleted from the server')).toBeVisible()
	const removes = page.getByRole('button', { name: /^Remove this secret/ })
	await expect(removes).toHaveCount(2)
	await removes.first().focus()
	await page.keyboard.press('Enter')
	await expect(removes).toHaveCount(1)
	await expect(removes).toBeFocused()
	await page.keyboard.press('Enter')
	await expect(removes).toHaveCount(0)
	await expect(
		page.getByRole('heading', { name: 'Recent links on this device' }),
	).toBeFocused()
})

test('each recent row shows its status as it arrives', async ({ page }) => {
	const older = await createSecret(page, 'older row')
	await touchTap(page.getByRole('checkbox', { name: 'Remember' }))
	const newer = await createSecret(page, 'newer row')
	await touchTap(page.getByRole('checkbox', { name: 'Remember' }))
	const olderId = new URL(older.manage).pathname.split('/')[2]

	let release = () => {}
	const gate = new Promise<void>((resolve) => {
		release = resolve
	})
	await page.route('**/api/secrets/*/status', async (route) => {
		const path = new URL(route.request().url()).pathname
		if (path.includes(`/secrets/${olderId}/`)) await gate
		await route.fallback().catch(() => {})
	})

	await page.goto('/recent')
	const rows = page.locator('li.row')
	await expect(rows).toHaveCount(2)
	// The newest row answers first: it says its state while the older call waits.
	await expect(rows.nth(0).locator('.badge')).toHaveText('Not opened yet')
	await expect(rows.nth(1).locator('.badge')).toHaveText('Checking the link…')
	await expect(page.locator('ul.list')).toHaveAttribute('aria-busy', 'true')
	release()
	await expect(rows.nth(1).locator('.badge')).toHaveText('Not opened yet')
	await expect(page.locator('ul.list')).toHaveAttribute('aria-busy', 'false')
	expect(newer.manage).toContain('/manage#1.')
})
