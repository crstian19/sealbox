import { expect, test } from './fixtures.ts'
import { createRequest, createSecret } from './forms.ts'
import { touchTap } from './touch.ts'

/**
 * Files from a read stay downloadable for min(now + 10 minutes, expiry)
 * (spec §6.1). The pages say that before Reveal, show when the window ends,
 * warn once a minute before it closes and explain the 404 when it is over.
 */

/** rewriteFileExpiry changes the file grants' expires_at in a read response. */
async function rewriteFileExpiry(
	route: import('@playwright/test').Route,
	at: () => string,
): Promise<void> {
	const res = await route.fetch()
	const body = await res.json()
	body.file_grants = (body.file_grants ?? []).map(
		(g: { expires_at?: string }) => ({ ...g, expires_at: at() }),
	)
	await route.fulfill({ response: res, json: body })
}

/** localizedTime formats a date the way the page does. */
function localizedTime(page: import('@playwright/test').Page, iso: string) {
	return page.evaluate(
		(value) =>
			new Intl.DateTimeFormat(document.documentElement.lang.toLowerCase(), {
				dateStyle: 'medium',
				timeStyle: 'short',
			}).format(new Date(value)),
		iso,
	)
}

test('the download window is named before Reveal, shown with the files and warns a minute before the end', async ({
	page,
}) => {
	const { link } = await createSecret(page, 'deadline shown', {
		files: [
			{ name: 'data.txt', mimeType: 'text/plain', buffer: Buffer.from('ok') },
		],
	})
	await page.goto(link)
	await expect(
		page.getByText(/Files can be downloaded for 10 minutes after you reveal/),
	).toBeVisible()

	let deadline = ''
	await page.route('**/api/secrets/*/read', async (route) => {
		if (route.request().method() !== 'POST') return route.fallback()
		await rewriteFileExpiry(route, () => {
			deadline = new Date(Date.now() + 61_500).toISOString()
			return deadline
		})
	})
	await touchTap(page.getByRole('button', { name: 'Reveal secret' }))
	await expect(
		page.getByRole('heading', { name: 'Here is your secret' }),
	).toBeVisible()
	expect(deadline).not.toBe('')
	const formatted = await localizedTime(page, deadline)
	const line = page.getByTestId('files-deadline')
	await expect(line).toContainText('Files can be downloaded until')
	await expect(line).toContainText(formatted)

	// One polite message about a minute before the end, not a countdown.
	const warning = page.getByRole('status').filter({ hasText: '1 more minute' })
	await expect(warning).toBeVisible({ timeout: 6000 })
	const text = await warning.textContent()
	await page.waitForTimeout(1300)
	await expect(
		page.getByRole('status').filter({ hasText: 'minute' }),
	).toHaveCount(1)
	await expect(warning).toHaveText(text ?? '')
})

test('a download 404 after the window explains that the time is over', async ({
	page,
}) => {
	const { link } = await createSecret(page, 'window over', {
		files: [
			{ name: 'data.txt', mimeType: 'text/plain', buffer: Buffer.from('ok') },
		],
	})
	await page.goto(link)
	await page.route('**/api/secrets/*/read', async (route) => {
		if (route.request().method() !== 'POST') return route.fallback()
		await rewriteFileExpiry(route, () =>
			new Date(Date.now() - 1000).toISOString(),
		)
	})
	await touchTap(page.getByRole('button', { name: 'Reveal secret' }))
	await expect(page.locator('.file')).toHaveCount(1)
	await page.route('**/api/secrets/*/files/*', async (route) => {
		if (route.request().method() !== 'GET') return route.fallback()
		await route.fulfill({
			status: 404,
			contentType: 'application/problem+json',
			body: JSON.stringify({ status: 404, title: 'Not Found' }),
		})
	})
	await touchTap(page.getByRole('button', { name: 'Download data.txt' }))
	await expect(page.getByRole('alert')).toContainText(
		'The download time is over',
	)
	await expect(page.getByRole('alert')).toContainText(
		'10 minutes of revealing the secret',
	)
})

test('an answer with files says the window before opening, shows the end and explains an expired 404', async ({
	page,
}) => {
	test.slow()
	const { publicLink, privateLink } = await createRequest(page)
	await page.goto(publicLink)
	await expect(page.getByRole('button', { name: 'Add files' })).toBeVisible({
		timeout: 5000,
	})
	await page.locator('#attach-input').setInputFiles([
		{
			name: 'answer.txt',
			mimeType: 'text/plain',
			buffer: Buffer.from('ans'),
		},
	])
	await page.getByLabel('Secret', { exact: true }).fill('answer with a file')
	await touchTap(page.getByRole('button', { name: 'Send response' }))
	await expect(page.getByRole('heading', { name: 'Sent' })).toBeVisible({
		timeout: 20000,
	})

	await page.goto(privateLink)
	await expect(
		page.getByText(
			/If the answer includes files, they can be downloaded for 10 minutes after you open it/,
		),
	).toBeVisible()
	let deadline = ''
	await page.route('**/api/requests/*/read', async (route) => {
		if (route.request().method() !== 'POST') return route.fallback()
		await rewriteFileExpiry(route, () => {
			deadline = new Date(Date.now() + 61_500).toISOString()
			return deadline
		})
	})
	await touchTap(
		page.getByRole('button', { name: 'See if there is an answer' }),
	)
	await expect(
		page.getByRole('heading', { name: 'Here is your answer' }),
	).toBeVisible({ timeout: 20000 })
	await expect(page.locator('.file')).toHaveCount(1)
	const line = page.getByTestId('files-deadline')
	await expect(line).toContainText('Files can be downloaded until')
	await expect(line).toContainText(await localizedTime(page, deadline))
	await expect(
		page.getByRole('status').filter({ hasText: '1 more minute' }),
	).toBeVisible({ timeout: 6000 })

	await page.route('**/api/requests/*/response/files/*', async (route) => {
		if (route.request().method() !== 'GET') return route.fallback()
		await route.fulfill({
			status: 404,
			contentType: 'application/problem+json',
			body: JSON.stringify({ status: 404, title: 'Not Found' }),
		})
	})
	await touchTap(page.getByRole('button', { name: 'Download answer.txt' }))
	await expect(page.getByRole('alert')).toContainText(
		'10 minutes of opening the answer',
	)
})
