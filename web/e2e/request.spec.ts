import { expect, type Page, test } from '@playwright/test'

// Request-a-secret e2e (spec §4): against the auth-off server on port 18091.
// The browser does all the crypto, so the flows run through the real UI and
// a real server instead of helpers.

async function createRequest(page: Page, ttl?: string) {
	await page.goto('/request')
	await page.getByRole('button', { name: 'Create request' }).click()
	await expect(
		page.getByRole('heading', {
			name: 'How long should the request stay open?',
		}),
	).toBeVisible()
	if (ttl) await page.getByLabel('Expires after').selectOption({ label: ttl })
	await page.getByRole('button', { name: 'Create the links' }).click()
	await expect(
		page.getByRole('heading', { name: 'Your request links are ready' }),
	).toBeVisible()
	const publicLink = await page.locator('#req-public').inputValue()
	const privateLink = await page.locator('#req-private').inputValue()
	return { publicLink, privateLink }
}

/** apiCalls records every /api/ request the page makes. */
function apiCalls(page: Page): string[] {
	const calls: string[] = []
	page.on('request', (req) => {
		if (
			req.url().includes('/api/secrets') ||
			req.url().includes('/api/requests')
		) {
			calls.push(`${req.method()} ${req.url()}`)
		}
	})
	return calls
}

test('the home page links to the request flow and back', async ({ page }) => {
	await page.goto('/')
	await page.getByRole('link', { name: 'Request a secret instead' }).click()
	await expect(
		page.getByRole('heading', { name: 'Request a secret' }),
	).toBeVisible()
	await page.getByRole('link', { name: 'Share a secret instead' }).click()
	await expect(
		page.getByRole('heading', { name: 'Share a secret' }),
	).toBeVisible()
})

test('create a request, respond once, then gone; open once, then gone', async ({
	page,
	browser,
}) => {
	const { publicLink, privateLink } = await createRequest(page)
	expect(publicLink).toMatch(
		/\/r\/[A-Za-z0-9_-]{22}#2\.[A-Za-z0-9_-]{43}\.[A-Za-z0-9_-]{43}$/,
	)
	expect(privateLink).toMatch(
		/\/r\/[A-Za-z0-9_-]{22}\/open#2\.[A-Za-z0-9_-]{43}$/,
	)

	// The person with the secret answers through the public link, in a
	// fresh context without cookies, exactly like a real recipient.
	const senderContext = await browser.newContext()
	const sender = await senderContext.newPage()
	await sender.goto(publicLink)
	// The fragment leaves the address bar as soon as the page reads it.
	await expect(sender).not.toHaveURL(/#/)
	await expect(sender).toHaveURL(/\/r\/[A-Za-z0-9_-]{22}$/)
	await sender.getByLabel('Secret', { exact: true }).fill('the answer is 42')
	await sender.getByRole('button', { name: 'Send response' }).click()
	await expect(sender.getByRole('heading', { name: 'Sent' })).toBeVisible()
	// First write wins: responding again with the same link is not found.
	await sender.goto(publicLink)
	await expect(
		sender.getByRole('heading', { name: 'This secret is not available' }),
	).toBeVisible()
	await senderContext.close()

	// The requester opens the answer through the private link.
	const openerContext = await browser.newContext()
	const opener = await openerContext.newPage()
	await opener.goto(privateLink)
	await expect(opener).not.toHaveURL(/#/)
	// Nothing is fetched before the click: a link preview must not burn it.
	await expect(
		opener.getByRole('button', { name: 'Reveal answer' }),
	).toBeVisible()
	await opener.getByRole('button', { name: 'Reveal answer' }).click()
	await expect(opener.locator('#answer-text')).toHaveText('the answer is 42')
	// One view: revealing again shows the answer is gone.
	await opener.goto(privateLink)
	await opener.getByRole('button', { name: 'Reveal answer' }).click()
	await expect(
		opener.getByRole('heading', { name: 'This answer is not available' }),
	).toBeVisible()
	await openerContext.close()
})

test('a tampered public link shows the mismatch error and sends nothing', async ({
	page,
}) => {
	const { publicLink, privateLink } = await createRequest(page)
	const [base, fragment] = publicLink.split('#')
	const [version, hpk, r] = fragment.split('.')
	// Flip one character of H(pk): still a valid fragment, but the digest no
	// longer matches the key the server serves.
	const badHpk = (hpk[0] === 'A' ? 'B' : 'A') + hpk.slice(1)
	const tampered = `${base}#${version}.${badHpk}.${r}`

	const calls = apiCalls(page)
	await page.goto(tampered)
	await expect(
		page.getByRole('heading', { name: 'This link does not match the request' }),
	).toBeVisible()
	// The answer was never sealed: no PUT anywhere.
	expect(calls.filter((c) => c.startsWith('PUT'))).toEqual([])

	// The request is untouched: the real private link still opens it.
	await page.goto(privateLink)
	await expect(
		page.getByRole('heading', { name: 'Someone answered your request' }),
	).toBeVisible()
})

test('a broken fragment shows the broken-link state', async ({ page }) => {
	const { publicLink } = await createRequest(page)
	const base = publicLink.split('#')[0]
	// A short fragment cannot be a suite 2 fragment.
	await page.goto(`${base}#2.aabbcc`)
	await expect(
		page.getByRole('heading', { name: 'This secret is not available' }),
	).toBeVisible()
	// No fragment at all is the same broken-link state.
	await page.goto(base)
	await expect(
		page.getByRole('heading', { name: 'This secret is not available' }),
	).toBeVisible()
})

test('the open page makes no API call before the reveal click', async ({
	page,
}) => {
	const { privateLink } = await createRequest(page)
	const calls = apiCalls(page)
	await page.goto(privateLink)
	await expect(
		page.getByRole('button', { name: 'Reveal answer' }),
	).toBeVisible()
	expect(calls).toEqual([])
})

test('the private link without its fragment cannot open anything', async ({
	page,
}) => {
	const { privateLink } = await createRequest(page)
	const base = privateLink.split('#')[0]
	await page.goto(base)
	await expect(
		page.getByRole('heading', { name: 'This private link is not valid' }),
	).toBeVisible()
})
