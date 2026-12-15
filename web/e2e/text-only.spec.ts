import { expect, test } from './fixtures.ts'
import { touchTap } from './touch.ts'

/** Go to a page after its limits call landed, so the form is fully shown. */
async function gotoLoaded(page: import('@playwright/test').Page, path: string) {
	const limits = page.waitForResponse(
		(res) => res.url().endsWith('/api/limits') && res.status() === 200,
	)
	await page.goto(path)
	await limits
}

/** The text-only instance (SEALBOX_MAX_FILES=0) shows no attach control or hint. */
test('create page hides attachments when files are off', async ({ page }) => {
	await gotoLoaded(page, '/')
	await expect(
		page.getByRole('heading', { name: 'Share a secret' }),
	).toBeVisible()
	await expect(page.getByLabel('Secret', { exact: true })).toBeVisible()
	await expect(page.getByRole('button', { name: 'Add files' })).toHaveCount(0)
	await expect(page.locator('#attach-input')).toHaveCount(0)
	await expect(page.locator('#attach-hint')).toHaveCount(0)
	await expect(page.locator('input[type="file"]')).toHaveCount(0)
})

test('respond page hides attachments when files are off and sends text', async ({
	page,
	browser,
	csp,
}) => {
	// Create a request on the text-only instance through the real UI.
	await page.goto('/request')
	await touchTap(page.getByRole('button', { name: 'Create request' }))
	await expect(
		page.getByRole('heading', {
			name: 'How long should the request stay open?',
		}),
	).toBeVisible()
	await touchTap(page.getByRole('button', { name: 'Create the links' }))
	await expect(
		page.getByRole('heading', { name: 'Your request links are ready' }),
	).toBeVisible()
	const publicLink = await page.locator('#req-public').inputValue()

	const senderContext = await csp.context(browser)
	const sender = await senderContext.newPage()
	const limits = sender.waitForResponse(
		(res) => res.url().endsWith('/api/limits') && res.status() === 200,
	)
	await sender.goto(publicLink)
	await limits
	await expect(
		sender.getByRole('heading', { name: 'Someone asked you for a secret' }),
	).toBeVisible()
	await expect(sender.getByRole('button', { name: 'Add files' })).toHaveCount(0)
	await expect(sender.locator('#attach-input')).toHaveCount(0)
	await expect(sender.locator('#attach-hint')).toHaveCount(0)
	await expect(sender.locator('input[type="file"]')).toHaveCount(0)

	// A text-only response still works on a text-only instance.
	await sender.getByLabel('Secret', { exact: true }).fill('text only answer')
	await touchTap(sender.getByRole('button', { name: 'Send response' }))
	await expect(sender.getByRole('heading', { name: 'Sent' })).toBeVisible({
		timeout: 15000,
	})
	await senderContext.close()
})
