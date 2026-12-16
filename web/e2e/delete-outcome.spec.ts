import { expect, type Locator, type Page, test } from './fixtures.ts'
import { createSecret } from './forms.ts'
import { touchTap } from './touch.ts'

/**
 * The delete sheet reports the outcome of its promise: a refused DELETE is
 * not Deleted, it can be retried, and Escape closes a hold before it completes
 * without the pending frame still firing later.
 */

/** holdKey holds the focused hold key past the hold time. */
async function holdKey(page: Page) {
	await page.keyboard.down('Space')
	await page.waitForTimeout(1900)
	await page.keyboard.up('Space')
}

async function openSheet(page: Page, trigger: Locator) {
	await touchTap(trigger)
	const hold = page.getByRole('button', {
		name: /Hold to delete permanently/,
	})
	await expect(hold).toBeFocused()
	return hold
}

test('a failed DELETE never shows Deleted and can be retried', async ({
	page,
}) => {
	const { link, manage } = await createSecret(page, 'failed delete')
	let release!: () => void
	const gate = new Promise<void>((resolve) => {
		release = resolve
	})
	await page.route(/\/api\/secrets\/[^/]+$/, async (route) => {
		if (route.request().method() !== 'DELETE') return route.fallback()
		await gate
		await route.fulfill({ status: 500 })
	})

	await page.goto(manage)
	await expect(page.getByText('Not opened yet')).toBeVisible()
	await openSheet(page, page.getByRole('button', { name: 'Delete secret now' }))
	await page.keyboard.down('Space')
	const pending = page.getByRole('button', { name: 'Deleting…' })
	await expect(pending).toBeVisible()
	await page.keyboard.up('Space')
	// While pending the sheet cannot be dismissed, so the outcome stays visible.
	await page.keyboard.press('Escape')
	await expect(page.getByRole('dialog')).toBeVisible()

	release()
	const dialog = page.getByRole('dialog')
	await expect(dialog).toContainText('The secret could not be deleted')
	// The sheet's live region says it once; no page alert repeats it.
	await expect(
		page
			.locator('[role="alert"], [role="status"], [aria-live]')
			.filter({ hasText: 'The secret could not be deleted' }),
	).toHaveCount(1)
	await expect(page.locator('.badge[data-state="burned"]')).toHaveCount(0)
	await expect(page.locator('.badge[data-state="ready"]')).toHaveText(
		'Not opened yet',
	)

	// The secret is still there, and a retry deletes it for real.
	await page.unroute(/\/api\/secrets\/[^/]+$/)
	await expect(
		page.getByRole('button', { name: /Hold to delete permanently/ }),
	).toBeVisible()
	await page.keyboard.down('Space')
	await page.waitForTimeout(1900)
	await page.keyboard.up('Space')
	await expect(page.locator('.badge[data-state="burned"]')).toBeVisible()
	await page.goto(link)
	await expect(
		page.getByRole('heading', { name: 'This secret is not available' }),
	).toBeVisible()
})

test('a failed DELETE on the created page never shows the deleted card', async ({
	page,
}) => {
	await createSecret(page, 'created delete failure')
	await page.route(/\/api\/secrets\/[^/]+$/, (route) => {
		if (route.request().method() !== 'DELETE') return route.fallback()
		return route.fulfill({ status: 500 })
	})
	await openSheet(page, page.getByRole('button', { name: 'Delete secret now' }))
	await holdKey(page)
	await expect(page.getByRole('dialog')).toContainText(
		'The secret could not be deleted',
	)
	await expect(
		page
			.locator('[role="alert"], [role="status"], [aria-live]')
			.filter({ hasText: 'The secret could not be deleted' }),
	).toHaveCount(1)
	await expect(
		page.getByRole('heading', { name: 'The secret has been deleted.' }),
	).toHaveCount(0)
	await expect(page.locator('.badge', { hasText: 'Deleted' })).toHaveCount(0)
	await expect(
		page.getByRole('heading', { name: 'Your link is ready' }),
	).toBeVisible()
})

test('Escape in the middle of a hold deletes nothing, even after the hold time', async ({
	page,
}) => {
	const { link, manage } = await createSecret(page, 'escape during hold')
	await page.goto(manage)
	await expect(page.getByText('Not opened yet')).toBeVisible()
	await openSheet(page, page.getByRole('button', { name: 'Delete secret now' }))
	await page.keyboard.down('Space')
	await page.waitForTimeout(350)
	await page.keyboard.press('Escape')
	await expect(page.getByRole('dialog')).toBeHidden()
	// Keep past what would have been the hold time: the closed sheet must not
	// still complete from a frame left running.
	await page.waitForTimeout(2200)
	await page.keyboard.up('Space')
	await expect(page.locator('.badge[data-state="burned"]')).toHaveCount(0)
	await expect(page.locator('.badge[data-state="ready"]')).toBeVisible()
	await page.goto(link)
	await touchTap(page.getByRole('button', { name: 'Reveal secret' }))
	await expect(page.locator('.secret-box .real')).toHaveText(
		'escape during hold',
	)
})

test('a DELETE without an answer does not claim the secret is still there', async ({
	page,
}) => {
	const { manage } = await createSecret(page, 'lost answer')
	// The server deletes it and the answer is lost on the way.
	await page.route(/\/api\/secrets\/[^/]+$/, async (route) => {
		if (route.request().method() !== 'DELETE') return route.fallback()
		await route.fetch()
		await route.abort('connectionreset')
	})
	await page.goto(manage)
	await openSheet(page, page.getByRole('button', { name: 'Delete secret now' }))
	await holdKey(page)
	await expect(page.getByRole('dialog')).toContainText(
		'the secret may be deleted already',
	)
	// Trying again settles it.
	await page.unroute(/\/api\/secrets\/[^/]+$/)
	await expect(
		page.getByRole('button', { name: /Hold to delete permanently/ }),
	).toBeVisible()
	await holdKey(page)
	await expect(page.locator('.badge[data-state="burned"]')).toBeVisible()
})

test('two presses delete without holding, and one press does not', async ({
	page,
}) => {
	const { manage } = await createSecret(page, 'two presses')
	await page.goto(manage)
	await openSheet(page, page.getByRole('button', { name: 'Delete secret now' }))
	await page.keyboard.press('Enter')
	await expect(
		page.getByRole('button', { name: /Press again to delete/ }),
	).toBeVisible()
	// The second press counts only after a moment, so a double press is safe.
	await page.waitForTimeout(900)
	await expect(page.locator('.badge[data-state="burned"]')).toHaveCount(0)
	await page.keyboard.press('Enter')
	await expect(page.locator('.badge[data-state="burned"]')).toBeVisible()
})

test('nothing behind the delete sheet can take focus', async ({ page }) => {
	const { manage } = await createSecret(page, 'inert page')
	await page.goto(manage)
	await openSheet(page, page.getByRole('button', { name: 'Delete secret now' }))
	for (let i = 0; i < 6; i++) {
		await page.keyboard.press('Tab')
		expect(
			await page.evaluate(
				() =>
					document.activeElement === document.body ||
					document.activeElement?.closest('[role="dialog"], dialog') !== null,
			),
		).toBe(true)
	}
})
