import { expect, test } from './fixtures.ts'

// GitHub e2e: the instance runs with SEALBOX_AUTH=github against the fake
// GitHub provider (web/e2e/github-provider.ts, port 18094). This project's
// baseURL is the github-mode sealbox on port 18095 (see playwright.config.ts
// and the dev-only SEALBOX_GITHUB_URL / SEALBOX_GITHUB_API_URL overrides).

// The fake provider signs this email for the default (member) user; it must
// match what the header shows after sign-in.
const EMAIL = 'member@e2e.example'

test('signed out: the create page shows the sign-in gate with the GitHub label', async ({
	page,
}) => {
	await page.goto('/')
	await expect(
		page.getByRole('heading', { name: 'Sign in to create a secret' }),
	).toBeVisible()
	await expect(
		page.getByRole('button', { name: 'Sign in with GitHub' }),
	).toBeVisible()
	// The secret form is not shown while signed out.
	await expect(page.getByLabel('Secret', { exact: true })).not.toBeVisible()
})

test('sign in lands back on / signed in with the email in the header', async ({
	page,
}) => {
	await page.goto('/')
	await page.getByRole('button', { name: 'Sign in with GitHub' }).click()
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
	await page.getByRole('button', { name: 'Sign in with GitHub' }).click()
	await expect(page.getByLabel('Secret', { exact: true })).toBeVisible()

	const secret = 'db-prod admin: Tz4!wK3#mFr8'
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
	await page.getByRole('button', { name: 'Sign in with GitHub' }).click()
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

// A user who is not an active member of the allowed org cannot sign in: the
// fake provider answers "pending" for that user when the browser drops the
// gh_user=outsider cookie on the provider origin (see github-provider.ts).
test('a GitHub user who is not an active member of the org cannot sign in', async ({
	page,
	context,
}) => {
	await context.addCookies([
		{ name: 'gh_user', value: 'outsider', url: 'http://127.0.0.1:18094' },
	])

	await page.goto('/')
	await page.getByRole('button', { name: 'Sign in with GitHub' }).click()

	// The callback fails closed with the generic 403 page; the URL stays on
	// the sealbox, no session cookie is set and the identity leaks nothing.
	await expect(page.getByText('forbidden')).toBeVisible()
	// Signed out: the header carries no email address and no sign-out key.
	await page.goto('/')
	await expect(page.getByText(EMAIL)).not.toBeVisible()
	await expect(page.getByRole('button', { name: 'Sign out' })).toHaveCount(0)
})

test('sign out clears the header and gates creation again', async ({
	page,
}) => {
	await page.goto('/')
	await page.getByRole('button', { name: 'Sign in with GitHub' }).click()
	await expect(page.locator('header .email')).toHaveText(EMAIL)
	await expect(page.getByRole('button', { name: 'Sign out' })).toBeVisible()

	await page.getByRole('button', { name: 'Sign out' }).click()
	await expect(page).toHaveURL(/\/$/)
	await expect(
		page.getByRole('heading', { name: 'Sign in to create a secret' }),
	).toBeVisible()
	await expect(page.getByRole('button', { name: 'Sign out' })).not.toBeVisible()
})
