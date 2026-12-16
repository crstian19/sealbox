import type { Page } from '@playwright/test'
import { allowClipboard, expect, test } from './fixtures.ts'
import { createRequest, createSecret } from './forms.ts'
import { touchTap } from './touch.ts'

/**
 * The page asks before it is left while leaving would lose something that
 * exists nowhere else, and only then: a guard that cries wolf is clicked away.
 */

/** dialogs answers every dialog with `accept` and records its type. */
function dialogs(page: Page) {
	const log = { seen: [] as string[], accept: false }
	page.on('dialog', async (d) => {
		log.seen.push(d.type())
		if (log.accept) await d.accept()
		else await d.dismiss()
	})
	return log
}

/** goHome follows the logo, the link every page has. */
const goHome = (page: Page) => touchTap(page.locator('header a').first())

/** reload asks for it from inside the page, as the browser's own key does. */
const reload = (page: Page) =>
	page.evaluate(() => setTimeout(() => location.reload(), 0))

const heading = (page: Page, name: string) =>
	page.getByRole('heading', { name, exact: true })

/** copyIn presses the copy key of one field. */
async function copyIn(page: Page, id: string) {
	const key = page.locator(`.row:has(#${id}) button`)
	await touchTap(key)
	await expect(key).toHaveClass(/\bok\b/)
}

test.beforeEach(async ({ context, browserName }) => {
	await allowClipboard(context, browserName)
})

test('a draft asks before it is lost', async ({ page }) => {
	const log = dialogs(page)
	await page.goto('/')
	const field = page.getByLabel('Secret', { exact: true })
	const away = page.getByRole('link', { name: 'Request a secret instead' })
	await touchTap(field)
	await field.fill('half written')

	await touchTap(away)
	await expect.poll(() => log.seen).toEqual(['confirm'])
	await expect(field).toHaveValue('half written')

	await reload(page)
	await expect.poll(() => log.seen).toEqual(['confirm', 'beforeunload'])
	await expect(field).toHaveValue('half written')

	log.accept = true
	await touchTap(away)
	await expect(heading(page, 'Request a secret')).toBeVisible()
})

test('a page with nothing to lose never asks', async ({ page }) => {
	const log = dialogs(page)
	await page.goto('/')
	const field = page.getByLabel('Secret', { exact: true })
	await touchTap(field)
	await field.fill('changed my mind')
	// The logo on its own page goes nowhere, so the draft is safe.
	await goHome(page)
	await expect(field).toHaveValue('changed my mind')
	await field.fill('')
	await touchTap(page.getByRole('link', { name: 'Request a secret instead' }))
	await expect(heading(page, 'Request a secret')).toBeVisible()
	expect(log.seen).toEqual([])
})

test('the last view of a secret asks until it is copied', async ({ page }) => {
	const { link } = await createSecret(page, 'only once')
	await page.goto(link)
	const log = dialogs(page)
	await touchTap(page.getByRole('button', { name: 'Reveal secret' }))
	await expect(heading(page, 'Here is your secret')).toBeVisible()

	await goHome(page)
	await expect.poll(() => log.seen).toEqual(['confirm'])
	await expect(page.locator('.secret-box .real')).toHaveText('only once')

	await touchTap(page.getByRole('button', { name: /^Copy secret/ }))
	await expect(page.getByRole('button', { name: /^Copied/ })).toBeVisible()
	await goHome(page)
	await expect(heading(page, 'Share a secret')).toBeVisible()
	expect(log.seen).toHaveLength(1)
})

test('a copy the browser refused does not count', async ({ page }) => {
	const { link } = await createSecret(page, 'copy refused')
	await page.addInitScript(() => {
		navigator.clipboard.writeText = () => Promise.reject(new Error('denied'))
	})
	await page.goto(link)
	const log = dialogs(page)
	await touchTap(page.getByRole('button', { name: 'Reveal secret' }))
	await touchTap(page.getByRole('button', { name: /^Copy secret/ }))
	await goHome(page)
	await expect.poll(() => log.seen).toEqual(['confirm'])

	// Neither does one word of it copied by hand.
	await page.locator('.secret-box .real').dblclick({ position: { x: 8, y: 8 } })
	await page.keyboard.press('ControlOrMeta+c')
	await goHome(page)
	await expect.poll(() => log.seen).toEqual(['confirm', 'confirm'])

	// The whole text copied by hand does.
	await page.locator('.secret-box .real').selectText()
	await page.keyboard.press('ControlOrMeta+c')
	await goHome(page)
	await expect(heading(page, 'Share a secret')).toBeVisible()
	expect(log.seen).toHaveLength(2)
})

test('a secret with views left never asks', async ({ page }) => {
	const { link } = await createSecret(page, 'twice', { views: '2 times' })
	await page.goto(link)
	const log = dialogs(page)
	await touchTap(page.getByRole('button', { name: 'Reveal secret' }))
	await expect(heading(page, 'Here is your secret')).toBeVisible()
	await goHome(page)
	await expect(heading(page, 'Share a secret')).toBeVisible()
	expect(log.seen).toEqual([])
})

test('files ask until every one is downloaded', async ({ page }) => {
	const files = ['a.txt', 'b.txt'].map((name) => ({
		name,
		mimeType: 'text/plain',
		buffer: Buffer.from(name),
	}))
	const { link } = await createSecret(page, '', { files })
	await page.goto(link)
	const log = dialogs(page)
	await touchTap(page.getByRole('button', { name: 'Reveal secret' }))
	for (const [i, f] of files.entries()) {
		await goHome(page)
		await expect.poll(() => log.seen).toHaveLength(i + 1)
		const download = page.waitForEvent('download')
		await touchTap(page.getByRole('button', { name: `Download ${f.name}` }))
		await download
		await expect(page.locator('.file').nth(i).locator('.key.ok')).toBeVisible()
	}
	await goHome(page)
	await expect(heading(page, 'Share a secret')).toBeVisible()
	expect(log.seen).toHaveLength(2)
})

test('a new link asks until it is copied', async ({ page }) => {
	await createSecret(page, 'linked')
	const log = dialogs(page)
	const another = page.getByRole('button', { name: 'Share another secret' })
	await reload(page)
	await expect.poll(() => log.seen).toEqual(['beforeunload'])
	await touchTap(another)
	await expect.poll(() => log.seen).toEqual(['beforeunload', 'confirm'])
	await expect(heading(page, 'Your link is ready')).toBeVisible()

	await copyIn(page, 'link')
	await touchTap(another)
	await expect(heading(page, 'Share a secret')).toBeVisible()
	expect(log.seen).toHaveLength(2)
})

test('the link and the key copied apart count as the link', async ({
	page,
}) => {
	await createSecret(page, 'split')
	const log = dialogs(page)
	await touchTap(page.locator('details.more > summary'))
	await copyIn(page, 'link-no-key')
	await touchTap(page.getByRole('button', { name: 'Share another secret' }))
	await expect.poll(() => log.seen).toEqual(['confirm'])
	await copyIn(page, 'key-only')
	await touchTap(page.getByRole('button', { name: 'Share another secret' }))
	await expect(heading(page, 'Share a secret')).toBeVisible()
	expect(log.seen).toHaveLength(1)
})

test('request links ask until both are copied', async ({ page }) => {
	await createRequest(page)
	const log = dialogs(page)
	const away = page.getByRole('link', { name: 'Share a secret instead' })
	await copyIn(page, 'req-public')
	await touchTap(away)
	await expect.poll(() => log.seen).toEqual(['confirm'])
	await copyIn(page, 'req-private')
	await touchTap(away)
	await expect(heading(page, 'Share a secret')).toBeVisible()
	expect(log.seen).toHaveLength(1)
})

test('an answer asks on both sides', async ({ page }) => {
	const { publicLink, privateLink } = await createRequest(page)
	const log = dialogs(page)
	log.accept = true
	await page.goto(publicLink)
	log.seen.length = 0
	log.accept = false
	const field = page.getByLabel('Secret', { exact: true })
	await touchTap(field)
	await field.fill('for you')
	await goHome(page)
	await expect.poll(() => log.seen).toEqual(['confirm'])
	await touchTap(page.getByRole('button', { name: 'Send response' }))
	await expect(heading(page, 'Sent')).toBeVisible()
	await goHome(page)
	await expect(heading(page, 'Share a secret')).toBeVisible()
	expect(log.seen).toHaveLength(1)

	await page.goto(privateLink)
	await touchTap(page.getByRole('button', { name: 'Open the answer' }))
	await expect(heading(page, 'Here is your answer')).toBeVisible()
	await goHome(page)
	await expect.poll(() => log.seen).toHaveLength(2)
	await touchTap(page.getByRole('button', { name: /^Copy answer/ }))
	await expect(page.getByRole('button', { name: /^Copied/ })).toBeVisible()
	await goHome(page)
	await expect(heading(page, 'Share a secret')).toBeVisible()
	expect(log.seen).toHaveLength(2)
})

test('handing the link to a mail program does not ask', async ({ page }) => {
	await createSecret(page, 'mailed')
	const log = dialogs(page)
	await touchTap(page.getByRole('link', { name: 'Send by email' }))
	await page.waitForTimeout(500)
	await expect(heading(page, 'Your link is ready')).toBeVisible()
	expect(log.seen).toEqual([])
})
