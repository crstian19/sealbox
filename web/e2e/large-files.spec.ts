import { expect, test } from './fixtures.ts'
import { touchTap } from './touch.ts'

/**
 * Spec §3.6: above the in-memory budget and without the File System Access
 * API, the client refuses before calling read, so no view is spent.
 *
 * The padded size is faked by rewriting only the `files` field of the real
 * meta response, so no 64 MiB upload is needed.
 */
test('large files are refused before the view on browsers without file system access', async ({
	page,
	context,
}) => {
	// Create a real secret with one small file; only the meta sizes are faked.
	await page.goto('/')
	await expect(page.getByRole('button', { name: 'Add files' })).toBeVisible({
		timeout: 5000,
	})
	await page.locator('#attach-input').setInputFiles([
		{
			name: 'small.txt',
			mimeType: 'text/plain',
			buffer: Buffer.from('tiny content'),
		},
	])
	await touchTap(page.getByRole('button', { name: 'Create link' }))
	await expect(
		page.getByRole('heading', { name: 'Your link is ready' }),
	).toBeVisible({ timeout: 20000 })
	const link = await page.locator('#link').inputValue()

	const page2 = await context.newPage()

	// Simulate Firefox / Safari / iOS: no File System Access API.
	await page2.addInitScript(() => {
		delete (window as unknown as { showSaveFilePicker?: unknown })
			.showSaveFilePicker
	})

	// Count any request to /read: the refusal must happen before it.
	let readRequests = 0
	page2.on('request', (req) => {
		if (new URL(req.url()).pathname.endsWith('/read')) readRequests++
	})

	// Return the real meta with a padded size above the 64 MiB budget.
	await page2.route('**/api/secrets/*/meta', async (route) => {
		const res = await route.fetch()
		const body = await res.json()
		body.files = [{ padded_size: 70 * 1024 * 1024 }]
		await route.fulfill({ response: res, json: body })
	})

	await page2.goto(link)

	// The refusal message is shown and the reveal button is disabled.
	await expect(page2.getByRole('alert')).toContainText('too large')
	await expect(
		page2.getByRole('button', { name: 'Reveal secret' }),
	).toBeDisabled()

	// Give any stray request a moment, then assert none was made: no view
	// was spent.
	await page2.waitForTimeout(1000)
	expect(readRequests).toBe(0)
})
