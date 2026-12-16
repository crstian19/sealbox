import type { Page } from '@playwright/test'
import { expect, test } from './fixtures.ts'
import { answerRequest, createRequest, createSecret } from './forms.ts'
import { touchTap } from './touch.ts'

/**
 * A call that gets no answer is not a verdict: the page says the connection
 * failed, keeps the key in memory and offers a retry that works. Only a read
 * may have spent a view before its answer was lost, and the page says so.
 */

const NO_ANSWER = 'No answer from the server'
const MAY_BE_SPENT = 'may have used a view'

/** failOnce drops the first call to a route before it leaves the browser. */
async function failOnce(page: Page, url: string, method?: string) {
	let failed = false
	await page.route(url, async (route) => {
		if (failed || (method && route.request().method() !== method)) {
			await route.fallback()
			return
		}
		failed = true
		await route.abort('internetdisconnected')
	})
}

const retryKey = (page: Page) => page.getByRole('button', { name: 'Try again' })

test('a secret whose metadata got no answer can be retried', async ({
	page,
}) => {
	const { link } = await createSecret(page, 'meta without a network')
	await failOnce(page, '**/api/secrets/*/meta')
	await page.goto(link)
	await expect(page.getByRole('alert')).toContainText(NO_ANSWER)
	await touchTap(retryKey(page))
	await touchTap(page.getByRole('button', { name: 'Reveal secret' }))
	await expect(page.locator('.secret-box .real')).toHaveText(
		'meta without a network',
	)
})

test('a reveal that got no answer keeps the key and can be retried', async ({
	page,
}) => {
	const { link } = await createSecret(page, 'read without a network')
	await failOnce(page, '**/api/secrets/*/read')
	await page.goto(link)
	await touchTap(page.getByRole('button', { name: 'Reveal secret' }))
	await expect(page.getByRole('alert')).toContainText(MAY_BE_SPENT)
	await touchTap(retryKey(page))
	await expect(page.locator('.secret-box .real')).toHaveText(
		'read without a network',
	)
})

test('a reveal whose answer was lost says the view may be used', async ({
	page,
}) => {
	const { link } = await createSecret(page, 'lost on the way back')
	let first = true
	await page.route('**/api/secrets/*/read', async (route) => {
		if (!first) return route.fallback()
		first = false
		// The server runs the read; only its answer never arrives.
		await route.fetch()
		await route.abort('connectionreset')
	})
	await page.goto(link)
	await touchTap(page.getByRole('button', { name: 'Reveal secret' }))
	await expect(page.getByRole('alert')).toContainText(MAY_BE_SPENT)
	// Now the server has spoken: the only view is spent.
	await touchTap(retryKey(page))
	await expect(
		page.getByRole('heading', { name: 'This secret is not available' }),
	).toBeVisible()
})

test('an answer that could not be fetched can be retried', async ({ page }) => {
	const { publicLink, privateLink } = await createRequest(page)
	await answerRequest(page, publicLink, 'the answer survives')
	await failOnce(page, '**/api/requests/*/response/meta')
	await failOnce(page, '**/api/requests/*/read')
	await page.goto(privateLink)
	await touchTap(
		page.getByRole('button', { name: 'See if there is an answer' }),
	)
	// The metadata spends nothing, so nothing suggests it did.
	await expect(page.getByRole('alert')).toContainText(NO_ANSWER)
	await touchTap(retryKey(page))
	await expect(page.getByRole('alert')).toContainText(MAY_BE_SPENT)
	await touchTap(page.locator('button.key.err'))
	await expect(page.locator('.answer-box .real')).toHaveText(
		'the answer survives',
	)
})

test('a request that could not be loaded can be retried', async ({ page }) => {
	const { publicLink } = await createRequest(page)
	await failOnce(page, '**/api/requests/*', 'GET')
	await page.goto(publicLink)
	await expect(page.getByRole('alert')).toContainText(NO_ANSWER)
	await touchTap(retryKey(page))
	await expect(
		page.getByRole('button', { name: 'Send response' }),
	).toBeVisible()
})

test('a status that could not be loaded can be retried', async ({ page }) => {
	const { manage } = await createSecret(page, 'status without a network')
	await failOnce(page, '**/api/secrets/*/status')
	await page.goto(manage)
	await expect(page.getByRole('alert')).toContainText(NO_ANSWER)
	await touchTap(retryKey(page))
	await expect(page.getByText('Not opened yet')).toBeVisible()
})
