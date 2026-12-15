import { expect, test } from './fixtures.ts'
import { createRequest, createSecret } from './forms.ts'
import { touchTap } from './touch.ts'

/**
 * A reload loses the key, because the fragment leaves the address bar (spec
 * §3.2). The link is still good, and the page must say how to go on.
 */

test('a reload says to open the original link again', async ({ page }) => {
	const { link, manage } = await createSecret(page, 'reloaded')
	const { publicLink, privateLink } = await createRequest(page)
	for (const url of [link, manage, publicLink, privateLink]) {
		await page.goto(url)
		await expect(page).not.toHaveURL(/#/)
		await page.reload()
		await expect(page.locator('main')).toContainText(/open (it|the .*) again/i)
		await expect(page.locator('main')).not.toContainText(
			/not available|not valid/,
		)
	}
})

test('a second responder is told about the request, not a secret', async ({
	page,
}) => {
	const { publicLink } = await createRequest(page)
	await page.goto(publicLink)
	await page.getByLabel('Secret', { exact: true }).fill('first')
	await touchTap(page.getByRole('button', { name: 'Send response' }))
	await expect(page.getByRole('heading', { name: 'Sent' })).toBeVisible()
	await page.goto(publicLink)
	await expect(
		page.getByRole('heading', { name: 'This request is not available' }),
	).toBeVisible()
	await expect(page.getByText('answered already')).toBeVisible()
})
