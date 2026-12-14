import { expect, test } from './fixtures.ts'
import { touchTap } from './touch.ts'

/**
 * The reveal flow under faults (review findings W2, W3, W4):
 *
 * - a double Enter in the password field spends one view, never two;
 * - a 503 (the uniform backend fault) on meta or read is a retryable
 *   error, never the terminal gone state, and the retry succeeds;
 * - a 429 on meta leaves a retry the visitor can press.
 *
 * The faults are injected by intercepting the first call and letting the
 * second through to the real server, so the recovery is a real read.
 */

/** create makes a text-only secret and returns its link. */
async function create(page: import('@playwright/test').Page, text: string) {
	await page.goto('/')
	await page.getByLabel('Secret', { exact: true }).fill(text)
	await touchTap(page.getByRole('button', { name: 'Create link' }))
	await expect(
		page.getByRole('heading', { name: 'Your link is ready' }),
	).toBeVisible({ timeout: 20000 })
	const link = await page.locator('#link').inputValue()
	const manage = await page.locator('#manage').inputValue()
	return { link, manage }
}

/** readCount counts the requests to the read route on this page. */
function readCount(page: import('@playwright/test').Page) {
	let reads = 0
	page.on('request', (req) => {
		if (new URL(req.url()).pathname.endsWith('/read')) reads++
	})
	return () => reads
}

test('double Enter in the password field spends one view', async ({ page }) => {
	// Create a password-protected secret with the default single view.
	await page.goto('/')
	await page.getByLabel('Secret', { exact: true }).fill('double-submit probe')
	await touchTap(page.getByRole('checkbox', { name: 'Password (optional)' }))
	await page.getByLabel('Password', { exact: true }).fill('hunter2')
	await touchTap(page.getByRole('button', { name: 'Create link' }))
	await expect(
		page.getByRole('heading', { name: 'Your link is ready' }),
	).toBeVisible({ timeout: 20000 })
	const link = await page.locator('#link').inputValue()

	const countReads = readCount(page)
	// Hold the first read in flight for a moment, so the second Enter lands
	// while a reveal is running: that is the window the guard must close.
	await page.route('**/api/secrets/*/read', async (route) => {
		await new Promise((resolve) => setTimeout(resolve, 1000))
		await route.continue()
	})
	await page.goto(link)
	await page.getByLabel('Password', { exact: true }).fill('hunter2')
	// The impatient double submit: two Enters before the first read answers.
	// Press on the keyboard, not through the locator: the locator would wait
	// for the field, and a fast first read unmounts the form.
	await page.locator('#pw').focus()
	await page.keyboard.press('Enter')
	await page.keyboard.press('Enter')

	// One read, the secret, and no terminal state afterwards.
	await expect(
		page.getByRole('heading', { name: 'Here is your secret' }),
	).toBeVisible({ timeout: 20000 })
	await expect(page.locator('.secret-box .real')).toHaveText(
		'double-submit probe',
	)
	await page.waitForTimeout(750)
	expect(countReads()).toBe(1)
})

test('a 503 on meta shows a retry that recovers', async ({ page }) => {
	const { link } = await create(page, 'meta fault probe')

	let first = true
	await page.route('**/api/secrets/*/meta', async (route) => {
		if (first) {
			first = false
			await route.fulfill({
				status: 503,
				contentType: 'application/problem+json',
				body: JSON.stringify({ status: 503, title: 'Service Unavailable' }),
			})
			return
		}
		await route.continue()
	})

	await page.goto(link)
	// Not "this secret is not available": a retryable error with a way back.
	await expect(page.getByRole('alert')).toContainText('could not answer')
	await expect(
		page.getByRole('heading', { name: 'This secret is not available' }),
	).toHaveCount(0)

	await touchTap(page.getByRole('button', { name: 'Try again' }))
	await expect(
		page.getByRole('button', { name: 'Reveal secret' }),
	).toBeVisible()

	await touchTap(page.getByRole('button', { name: 'Reveal secret' }))
	await expect(page.locator('.secret-box .real')).toHaveText('meta fault probe')
})

test('a 503 on read keeps the page retryable and spends no view', async ({
	page,
}) => {
	const { link } = await create(page, 'read fault probe')
	const countReads = readCount(page)

	let first = true
	await page.route('**/api/secrets/*/read', async (route) => {
		if (first) {
			first = false
			await route.fulfill({
				status: 503,
				contentType: 'application/problem+json',
				body: JSON.stringify({ status: 503, title: 'Service Unavailable' }),
			})
			return
		}
		await route.continue()
	})

	await page.goto(link)
	await touchTap(page.getByRole('button', { name: 'Reveal secret' }))

	// A retryable error while the form stays usable, never "gone".
	await expect(page.getByRole('alert')).toContainText('could not answer')
	await expect(
		page.getByRole('heading', { name: 'This secret is not available' }),
	).toHaveCount(0)

	// The retry is a real read of the real secret: one view spent in total.
	await touchTap(page.getByRole('button', { name: 'Reveal secret' }))
	await expect(
		page.getByRole('heading', { name: 'Here is your secret' }),
	).toBeVisible({ timeout: 20000 })
	await expect(page.locator('.secret-box .real')).toHaveText('read fault probe')
	// The single view was spent exactly once: the intercepted 503 never
	// reached the store.
	await expect(page.getByText('This was the last view')).toBeVisible()
	await page.waitForTimeout(750)
	expect(countReads()).toBe(2)
})

test('a 429 on meta leaves a retry the visitor can press', async ({ page }) => {
	const { link } = await create(page, 'meta rate limit probe')

	let first = true
	await page.route('**/api/secrets/*/meta', async (route) => {
		if (first) {
			first = false
			await route.fulfill({
				status: 429,
				headers: { 'Retry-After': '30' },
			})
			return
		}
		await route.continue()
	})

	await page.goto(link)
	await expect(page.getByRole('alert')).toContainText('Too many requests')
	await expect(page.getByRole('button', { name: 'Try again' })).toBeVisible()

	await touchTap(page.getByRole('button', { name: 'Try again' }))
	await expect(
		page.getByRole('button', { name: 'Reveal secret' }),
	).toBeVisible()

	await touchTap(page.getByRole('button', { name: 'Reveal secret' }))
	await expect(
		page.getByRole('heading', { name: 'Here is your secret' }),
	).toBeVisible({ timeout: 20000 })
})

test('a failed meta retry marks the key as failed, then recovers', async ({
	page,
}) => {
	const { link } = await create(page, 'retry outcome probe')

	let calls = 0
	await page.route('**/api/secrets/*/meta', async (route) => {
		calls++
		if (calls <= 2) {
			await route.fulfill({
				status: 503,
				contentType: 'application/problem+json',
				body: JSON.stringify({ status: 503, title: 'Service Unavailable' }),
			})
			return
		}
		await route.continue()
	})

	await page.goto(link)
	await expect(page.getByRole('alert')).toContainText('could not answer')
	await touchTap(page.getByRole('button', { name: 'Try again' }))
	// The second failure puts the key in its failure state, not "saved".
	await expect(page.locator('button.key.err')).toBeVisible()
	await expect(
		page.getByRole('heading', { name: 'This secret is not available' }),
	).toHaveCount(0)

	// The same key can retry again and now succeeds.
	await touchTap(page.locator('button.key.err'))
	await expect(
		page.getByRole('button', { name: 'Reveal secret' }),
	).toBeVisible()
	await expect(page.getByRole('alert')).toHaveCount(0)
})

test('a 503 on a first manage load offers a retry that recovers', async ({
	page,
}) => {
	const { manage } = await create(page, 'manage load fault')

	let first = true
	await page.route('**/api/secrets/*/status', async (route) => {
		if (first) {
			first = false
			await route.fulfill({
				status: 503,
				contentType: 'application/problem+json',
				body: JSON.stringify({ status: 503, title: 'Service Unavailable' }),
			})
			return
		}
		await route.continue()
	})

	await page.goto(manage)
	await expect(page.getByRole('alert')).toContainText('could not answer')
	await expect(
		page.getByRole('heading', { name: 'This secret is not available' }),
	).toHaveCount(0)
	await touchTap(page.getByRole('button', { name: 'Try again' }))
	await expect(page.getByText('Not opened yet')).toBeVisible()
	await expect(page.getByRole('alert')).toHaveCount(0)
})

test('a 503 on manage Refresh keeps the status card and offers a retry', async ({
	page,
}) => {
	const { manage } = await create(page, 'manage refresh fault')
	await page.goto(manage)
	await expect(page.getByText('Not opened yet')).toBeVisible()

	let first = true
	await page.route('**/api/secrets/*/status', async (route) => {
		if (first) {
			first = false
			await route.fulfill({
				status: 503,
				contentType: 'application/problem+json',
				body: JSON.stringify({ status: 503, title: 'Service Unavailable' }),
			})
			return
		}
		await route.continue()
	})

	await touchTap(page.getByRole('button', { name: 'Refresh' }))
	await expect(page.getByRole('alert')).toContainText('could not answer')
	await expect(page.getByText('Not opened yet')).toBeVisible()
	await expect(
		page.getByRole('heading', { name: 'This secret is not available' }),
	).toHaveCount(0)

	await touchTap(page.getByRole('button', { name: 'Try again' }))
	await expect(page.getByRole('alert')).toHaveCount(0)
	await expect(page.getByText('Not opened yet')).toBeVisible()
})

test('a 429 on a first manage load leaves a retry the visitor can press', async ({
	page,
}) => {
	const { manage } = await create(page, 'manage load rate limit')

	let first = true
	await page.route('**/api/secrets/*/status', async (route) => {
		if (first) {
			first = false
			await route.fulfill({
				status: 429,
				headers: { 'Retry-After': '30' },
			})
			return
		}
		await route.continue()
	})

	await page.goto(manage)
	await expect(page.getByRole('alert')).toContainText('Too many requests')
	await expect(page.getByRole('button', { name: 'Try again' })).toBeVisible()
	await touchTap(page.getByRole('button', { name: 'Try again' }))
	await expect(page.getByText('Not opened yet')).toBeVisible()
})

test('a 429 on manage Refresh keeps the status card and offers a retry', async ({
	page,
}) => {
	const { manage } = await create(page, 'manage refresh rate limit')
	await page.goto(manage)
	await expect(page.getByText('Not opened yet')).toBeVisible()

	let first = true
	await page.route('**/api/secrets/*/status', async (route) => {
		if (first) {
			first = false
			await route.fulfill({
				status: 429,
				headers: { 'Retry-After': '30' },
			})
			return
		}
		await route.continue()
	})

	await touchTap(page.getByRole('button', { name: 'Refresh' }))
	await expect(page.getByRole('alert')).toContainText('Too many requests')
	await expect(page.getByText('Not opened yet')).toBeVisible()
	await expect(
		page.getByRole('heading', { name: 'This secret is not available' }),
	).toHaveCount(0)

	await touchTap(page.getByRole('button', { name: 'Try again' }))
	await expect(page.getByRole('alert')).toHaveCount(0)
	await expect(page.getByText('Not opened yet')).toBeVisible()
})
