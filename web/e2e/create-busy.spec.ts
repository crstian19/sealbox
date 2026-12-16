import type { Page } from '@playwright/test'
import { expect, test } from './fixtures.ts'
import { createRequest } from './forms.ts'

/**
 * While a draft is on its way the fields cannot take text: it would be
 * dropped when the form clears.
 */

/** hold keeps one call waiting until the returned function runs. */
async function hold(page: Page, url: string, method: string) {
	let release = () => {}
	const gate = new Promise<void>((resolve) => {
		release = resolve
	})
	await page.route(url, async (route) => {
		if (route.request().method() === method) await gate
		// The page may have cancelled the call while it was held.
		await route.fallback().catch(() => {})
	})
	return release
}

test('text typed while the link is created is not dropped', async ({
	page,
}) => {
	await page.goto('/')
	const release = await hold(page, '**/api/secrets', 'POST')
	const field = page.getByLabel('Secret', { exact: true })
	await field.fill('whole')
	await field.press('ControlOrMeta+Enter')
	await expect(field).not.toBeEditable()
	// Typing and the controls that write into the draft do nothing now.
	await page.keyboard.type(' and more')
	await expect(field).toHaveValue('whole')
	for (const name of ['Generate', 'Add files']) {
		const inert = await page
			.locator('button, [role=button]', { hasText: name })
			.first()
			.evaluate((el) => el.closest('[inert]') !== null)
		expect(inert, name).toBe(true)
	}
	release()
	await expect(
		page.getByRole('heading', { name: 'Your link is ready' }),
	).toBeVisible()
})

test('text typed while the answer is sent is not dropped', async ({ page }) => {
	const { publicLink } = await createRequest(page)
	await page.goto(publicLink)
	const release = await hold(page, '**/api/requests/*/response', 'PUT')
	const field = page.getByLabel('Secret', { exact: true })
	await field.fill('whole')
	await field.press('ControlOrMeta+Enter')
	await expect(field).not.toBeEditable()
	await page.keyboard.type(' and more')
	await expect(field).toHaveValue('whole')
	release()
	await expect(page.getByRole('heading', { name: 'Sent' })).toBeVisible()
})

test('the shortcut presses the form key so its saving label is announced', async ({
	page,
}) => {
	await page.goto('/')
	const releaseCreate = await hold(page, '**/api/secrets', 'POST')
	const field = page.getByLabel('Secret', { exact: true })
	await field.fill('from the shortcut')
	await field.press('ControlOrMeta+Enter')
	await expect(
		page.locator('[data-testid="create-submit"] button.key'),
	).toHaveAttribute('aria-label', 'Encrypting…')
	releaseCreate()
	await expect(
		page.getByRole('heading', { name: 'Your link is ready' }),
	).toBeVisible()
	await page.unroute('**/api/secrets')

	const { publicLink } = await createRequest(page)
	await page.goto(publicLink)
	const releaseSend = await hold(page, '**/api/requests/*/response', 'PUT')
	const answer = page.getByLabel('Secret', { exact: true })
	await answer.fill('answering from the shortcut')
	await answer.press('ControlOrMeta+Enter')
	await expect(
		page.locator('[data-testid="send-submit"] button.key'),
	).toHaveAttribute('aria-label', 'Encrypting…')
	releaseSend()
	await expect(page.getByRole('heading', { name: 'Sent' })).toBeVisible()
})

test('a create that fails gives the draft back', async ({ page }) => {
	await page.goto('/')
	await page.route('**/api/secrets', (route) => route.fulfill({ status: 503 }))
	const field = page.getByLabel('Secret', { exact: true })
	await field.fill('try again')
	await field.press('ControlOrMeta+Enter')
	await expect(page.getByRole('alert')).toBeVisible()
	await expect(field).toBeEditable()
	await expect(field).toHaveValue('try again')
})
