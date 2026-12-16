import { allowClipboard, expect, type Page, test } from './fixtures.ts'
import { createRequest, createSecret } from './forms.ts'
import { touchTap } from './touch.ts'

/**
 * The main flows run without console errors or uncaught page errors. The one
 * accepted message is the signed-out instance's 404 on /api/v1/me, which auth
 * off answers by design.
 */

const KNOWN = [/status of 404 \(Not Found\) http:\/\/\S+\/api\/v1\/me$/]

function watchProblems(page: Page): string[] {
	const problems: string[] = []
	page.on('console', (message) => {
		if (message.type() !== 'error') return
		const line = `${message.text()} ${message.location().url}`
		if (!KNOWN.some((pattern) => pattern.test(line))) problems.push(line)
	})
	page.on('pageerror', (error) => {
		problems.push(`pageerror ${error.message}`)
	})
	return problems
}

test.beforeEach(async ({ context, browserName }) => {
	await allowClipboard(context, browserName)
})

test('the main flows raise no console error', async ({ page }) => {
	// Every flow of the app in one test: more than the default on a busy runner.
	test.setTimeout(120_000)
	const problems = watchProblems(page)

	// Create a two-view secret, copy the link, reveal it in both views, and
	// delete it from the manage page.
	const { link, manage } = await createSecret(page, 'console quiet', {
		views: '2 times',
	})
	await touchTap(page.locator('.row:has(#link) button'))
	await expect(page.getByRole('button', { name: /^Copied/ })).toBeVisible()

	await page.goto(link)
	await touchTap(page.getByRole('button', { name: 'Reveal secret' }))
	await expect(page.locator('.secret-box .real')).toHaveText('console quiet')
	await touchTap(page.getByRole('checkbox', { name: 'Code view' }))
	await touchTap(page.getByRole('button', { name: /^Copy secret/ }))
	await expect(page.getByRole('button', { name: /^Copied/ })).toBeVisible()

	await page.goto(manage)
	await expect(page.getByText('1 / 2')).toBeVisible()
	await touchTap(page.getByRole('button', { name: 'Delete secret now' }))
	const hold = page.getByRole('button', {
		name: /Hold to delete permanently/,
	})
	await expect(hold).toBeFocused()
	await page.keyboard.down('Space')
	await page.waitForTimeout(1900)
	await page.keyboard.up('Space')
	await expect(page.locator('.badge[data-state="burned"]')).toBeVisible()

	// Request flow: create the links, answer, reveal the answer and copy it.
	const { publicLink, privateLink } = await createRequest(page)
	await page.goto(publicLink)
	await page.getByLabel('Secret', { exact: true }).fill('console answer')
	await touchTap(page.getByRole('button', { name: 'Send response' }))
	await expect(page.getByRole('heading', { name: 'Sent' })).toBeVisible()
	await page.goto(privateLink)
	await touchTap(page.getByRole('button', { name: 'Open the answer' }))
	await expect(page.locator('.answer-box .real')).toHaveText('console answer')
	await touchTap(page.getByRole('button', { name: /^Copy answer/ }))
	await expect(page.getByRole('button', { name: /^Copied/ })).toBeVisible()

	// Recent list and the generator's undo path.
	await page.goto('/recent')
	await expect(
		page.getByRole('heading', { name: 'Recent links on this device' }),
	).toBeVisible()
	await page.goto('/')
	await page.getByLabel('Secret', { exact: true }).fill('draft for undo')
	await touchTap(page.getByRole('button', { name: 'Generate' }))
	await touchTap(page.getByRole('button', { name: 'Undo' }))
	await expect(page.getByLabel('Secret', { exact: true })).toHaveValue(
		'draft for undo',
	)

	await expect.poll(() => problems).toEqual([])
})
