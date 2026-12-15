import { expect, test } from './fixtures.ts'
import { createRequest } from './forms.ts'

/** A refusal names the file, and counts text the way a reader does. */

test('a refused file is named, every one of them', async ({ page }) => {
	await page.route('**/api/limits', async (route) => {
		const response = await route.fetch()
		await route.fulfill({
			response,
			json: { ...(await response.json()), max_file_bytes: 5 },
		})
	})
	await page.goto('/')
	await expect(page.getByRole('button', { name: 'Add files' })).toBeVisible()
	await page.locator('#attach-input').setInputFiles(
		['big.bin', 'huge.bin', 'ok.txt'].map((name) => ({
			name,
			mimeType: 'application/octet-stream',
			buffer: Buffer.alloc(name === 'ok.txt' ? 2 : 10),
		})),
	)
	const alert = page.getByRole('alert')
	await expect(alert).toContainText('big.bin is too large. The limit is 5 B.')
	await expect(alert).toContainText('huge.bin is too large.')
	await expect(page.locator('.fname')).toHaveText(['ok.txt'])
})

test('the text limit is counted in characters, not bytes', async ({ page }) => {
	// 65536 bytes hold 32768 of these two-byte letters.
	for (const url of ['/', (await createRequest(page)).publicLink]) {
		await page.goto(url)
		const field = page.getByLabel('Secret', { exact: true })
		await field.fill('ñ'.repeat(40_000))
		await expect(page.getByText('too long')).toContainText(
			'Remove about 7232 characters',
		)
		await field.fill('ñ'.repeat(32_000))
		await expect(page.getByText('characters left')).toContainText('768')
	}
})
