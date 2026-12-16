import { expect, test } from './fixtures.ts'

// Auth e2e: the instance runs with SEALBOX_AUTH=oidc against the fake OIDC
// provider (web/e2e/oidc-provider.ts, port 18092). This project's baseURL is
// the auth-on sealbox on port 18093 (see playwright.config.ts).

// The provider signs the ID token with this email; it must match what the
// header shows after sign-in.
const EMAIL = 'user@acme.example'

test('signed out: the create page shows the sign-in gate', async ({ page }) => {
	await page.goto('/')
	await expect(
		page.getByRole('heading', { name: 'Sign in to create a secret' }),
	).toBeVisible()
	await expect(page.getByRole('button', { name: 'Sign in' })).toBeVisible()
	// The secret form is not shown while signed out.
	await expect(page.getByLabel('Secret', { exact: true })).not.toBeVisible()
	await page.setViewportSize({ width: 320, height: 800 })
	expect(
		await page.evaluate(
			() => (document.scrollingElement?.scrollWidth ?? 0) <= window.innerWidth,
		),
	).toBe(true)
})

test('sign in lands back on / signed in with the email in the header', async ({
	page,
}) => {
	await page.goto('/')
	await page.getByRole('button', { name: 'Sign in' }).click()
	// Back on / with the session cookie set.
	await expect(page).toHaveURL(/\/$/)
	await expect(
		page.getByRole('heading', { name: 'Share a secret' }),
	).toBeVisible()
	await expect(page.locator('header .email')).toHaveText(EMAIL)
	await expect(page.getByRole('button', { name: 'Sign out' })).toBeVisible()
})

test('create and reveal a secret while signed in', async ({ page }) => {
	await page.goto('/')
	await page.getByRole('button', { name: 'Sign in' }).click()
	await expect(page.getByLabel('Secret', { exact: true })).toBeVisible()

	const secret = 'db-prod admin: Hk7!vR2#pLq9'
	await page.getByLabel('Secret', { exact: true }).fill(secret)
	await page.getByRole('button', { name: 'Create link' }).click()
	await expect(
		page.getByRole('heading', { name: 'Your link is ready' }),
	).toBeVisible()
	const link = await page.locator('#link').inputValue()
	expect(link).toMatch(/\/s\/[A-Za-z0-9_-]{22}#1\.[A-Za-z0-9_-]{43}$/)

	await page.goto(link)
	await expect(page).not.toHaveURL(/#/)
	await page.getByRole('button', { name: 'Reveal secret' }).click()
	await expect(page.locator('.secret-box .real')).toHaveText(secret)
})

test('reveal in a fresh context without login works', async ({
	page,
	context,
	csp,
}) => {
	// Create a secret in this context (signed in), then open it in a fresh
	// context with no cookies: reading never needs an account.
	await page.goto('/')
	await page.getByRole('button', { name: 'Sign in' }).click()
	await expect(page.getByLabel('Secret', { exact: true })).toBeVisible()
	await page.getByLabel('Secret', { exact: true }).fill('fresh-context secret')
	await page.getByRole('button', { name: 'Create link' }).click()
	await expect(
		page.getByRole('heading', { name: 'Your link is ready' }),
	).toBeVisible()
	const link = await page.locator('#link').inputValue()

	const fresh = await csp.context(context.browser())
	const anon = await fresh.newPage()
	await anon.goto(link)
	await expect(
		anon.getByRole('button', { name: 'Reveal secret' }),
	).toBeVisible()
	await anon.getByRole('button', { name: 'Reveal secret' }).click()
	await expect(anon.locator('.secret-box .real')).toHaveText(
		'fresh-context secret',
	)
	await fresh.close()
})

test('sign out clears the header and gates creation again', async ({
	page,
}) => {
	await page.goto('/')
	await page.getByRole('button', { name: 'Sign in' }).click()
	await expect(page.locator('header .email')).toHaveText(EMAIL)
	await expect(page.getByRole('button', { name: 'Sign out' })).toBeVisible()

	await page.getByRole('button', { name: 'Sign out' }).click()
	await expect(page).toHaveURL(/\/$/)
	await expect(
		page.getByRole('heading', { name: 'Sign in to create a secret' }),
	).toBeVisible()
	await expect(page.getByRole('button', { name: 'Sign out' })).not.toBeVisible()
})

test('request-a-secret: /request is gated, answering is not', async ({
	page,
	context,
	csp,
}) => {
	// Reserving and completing a request is creation: gated like /.
	await page.goto('/request')
	await expect(
		page.getByRole('heading', { name: 'Sign in to create a secret' }),
	).toBeVisible()
	await expect(page.getByLabel('Secret', { exact: true })).not.toBeVisible()

	await page.getByRole('button', { name: 'Sign in' }).click()
	// Signing in from /request returns to /request, the page it came from.
	await expect(page).toHaveURL(/\/request$/)
	await page.getByRole('button', { name: 'Create request' }).click()
	await page.getByRole('button', { name: 'Create the links' }).click()
	await expect(
		page.getByRole('heading', { name: 'Your request links are ready' }),
	).toBeVisible()
	const publicLink = await page.locator('#req-public').inputValue()

	// The public link is the capability: answering works without login.
	const fresh = await csp.context(context.browser())
	const anon = await fresh.newPage()
	await anon.goto(publicLink)
	await anon.getByLabel('Secret', { exact: true }).fill('answer without login')
	await anon.getByRole('button', { name: 'Send response' }).click()
	await expect(anon.getByRole('heading', { name: 'Sent' })).toBeVisible()
	await fresh.close()
})
