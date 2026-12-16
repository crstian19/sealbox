import { expect, test } from './fixtures.ts'
import { touchTap } from './touch.ts'

/** Cancel keeps its word until the very end of the upload. */
test('cancel works while the upload is finishing', async ({ page }) => {
	await page.goto('/')
	await expect(page.getByRole('button', { name: 'Add files' })).toBeVisible()
	await page
		.locator('#attach-input')
		.setInputFiles([
			{ name: 'a.txt', mimeType: 'text/plain', buffer: Buffer.from('a') },
		])
	// The final call reaches the server, but its answer is slow.
	let release = () => {}
	const gate = new Promise<void>((resolve) => {
		release = resolve
	})
	let stored = false
	await page.route(/\/api\/secrets\/[^/]+$/, async (route) => {
		if (route.request().method() !== 'PUT') return route.fallback()
		const response = await route.fetch()
		stored = response.ok()
		await gate
		await route.fulfill({ response }).catch(() => {})
	})
	const burned = page.waitForResponse((r) => r.request().method() === 'DELETE')

	await touchTap(page.getByRole('button', { name: 'Create link' }))
	await expect(page.locator('.progress-text')).toHaveText('Finishing…')
	await expect.poll(() => stored).toBe(true)
	await touchTap(page.getByRole('button', { name: 'Cancel' }))
	await expect(page.getByText('Upload cancelled')).toBeVisible()
	// Cancelling is neither a failure nor a success: the key is idle again.
	await expect(
		page.locator('[data-testid="create-submit"] button.key'),
	).toHaveAttribute('aria-label', 'Create link')
	await expect(page.locator('button.key.err')).toHaveCount(0)
	await expect(page.locator('button.key.retry')).toHaveCount(0)
	// One message about the create: the cancelled notice, not the key's
	// plain label as well (the attach count is a different message).
	await expect(
		page
			.locator('[role="status"]')
			.filter({ hasText: /Upload cancelled|Create link|Failed/ }),
	).toHaveText('Upload cancelled. Nothing was shared.')
	// The record that was already complete is deleted.
	expect((await burned).status()).toBe(204)
	release()
	await page.waitForTimeout(300)
	await expect(
		page.getByRole('heading', { name: 'Your link is ready' }),
	).toHaveCount(0)
	await expect(page.locator('.fname')).toHaveText('a.txt')
})
