import * as crypto from 'node:crypto'
import * as fs from 'node:fs'
import { expect, type Page, test } from './fixtures.ts'
import {
	clearSelection,
	doubleClickText,
	dragText,
	selectedText,
} from './selection.ts'
import { touchTap } from './touch.ts'

// Request-a-secret e2e (spec §4): against the auth-off server on port 18091.
// The browser does all the crypto, so the flows run through the real UI and
// a real server instead of helpers.

async function createRequest(page: Page, ttl?: string) {
	await page.goto('/request')
	await touchTap(page.getByRole('button', { name: 'Create request' }))
	await expect(
		page.getByRole('heading', {
			name: 'How long should the request stay open?',
		}),
	).toBeVisible()
	if (ttl) {
		// The TTL choice is an aurora Select: a trigger that opens a
		// listbox of the same options a classic select offered.
		await touchTap(page.getByRole('button', { name: /^Expires after/ }))
		await touchTap(page.getByRole('option', { name: ttl }))
	}
	await touchTap(page.getByRole('button', { name: 'Create the links' }))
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
	await touchTap(page.getByRole('link', { name: 'Request a secret instead' }))
	await expect(
		page.getByRole('heading', { name: 'Request a secret' }),
	).toBeVisible()
	await touchTap(page.getByRole('link', { name: 'Share a secret instead' }))
	await expect(
		page.getByRole('heading', { name: 'Share a secret' }),
	).toBeVisible()
})

test('create a request, respond once, then gone; open once, then gone', async ({
	page,
	browser,
	csp,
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
	const senderContext = await csp.context(browser)
	const sender = await senderContext.newPage()
	await sender.goto(publicLink)
	// The fragment leaves the address bar as soon as the page reads it.
	await expect(sender).not.toHaveURL(/#/)
	await expect(sender).toHaveURL(/\/r\/[A-Za-z0-9_-]{22}$/)
	await sender.getByLabel('Secret', { exact: true }).fill('the answer is 42')
	await touchTap(sender.getByRole('button', { name: 'Send response' }))
	await expect(sender.getByRole('heading', { name: 'Sent' })).toBeVisible()
	// First write wins: responding again with the same link is not found.
	await sender.goto(publicLink)
	await expect(
		sender.getByRole('heading', { name: 'This request is not available' }),
	).toBeVisible()
	await senderContext.close()

	// The requester opens the answer through the private link.
	const openerContext = await csp.context(browser)
	const opener = await openerContext.newPage()
	await opener.goto(privateLink)
	await expect(opener).not.toHaveURL(/#/)
	// Nothing is fetched before the click: a link preview must not burn it.
	await expect(
		opener.getByRole('button', { name: 'See if there is an answer' }),
	).toBeVisible()
	await touchTap(
		opener.getByRole('button', { name: 'See if there is an answer' }),
	)
	await expect(opener.locator('.answer-box .real')).toHaveText(
		'the answer is 42',
	)
	await expect(opener.locator('main')).toContainText(
		'answer has been deleted from the server',
	)
	// The wave over the answer is decoration: it ends and leaves the text.
	await expect(opener.locator('.answer-box .layer')).toHaveCount(0)
	await expect(opener.locator('.answer-box .real')).toHaveText(
		'the answer is 42',
	)
	// Part of the answer can be taken on its own: a word by double click, a
	// run of characters by dragging over them.
	const answer = 'the answer is 42'
	await doubleClickText(
		opener,
		'.answer-box .real',
		answer.indexOf('answer'),
		'answer'.length,
	)
	expect(await selectedText(opener)).toBe('answer')
	await clearSelection(opener)
	await dragText(opener, '.answer-box .real', answer.indexOf('is 42'), 5)
	expect(await selectedText(opener)).toBe('is 42')
	// One view: revealing again shows the answer is gone.
	await opener.goto(privateLink)
	await touchTap(
		opener.getByRole('button', { name: 'See if there is an answer' }),
	)
	await expect(
		opener.getByRole('heading', { name: 'This answer is not available' }),
	).toBeVisible()
	await openerContext.close()
})

test('a failed key retry marks the respond key as failed, then recovers', async ({
	page,
}) => {
	const { publicLink } = await createRequest(page)

	let calls = 0
	await page.route('**/api/requests/*', async (route) => {
		if (route.request().method() !== 'GET') {
			await route.continue()
			return
		}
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

	await page.goto(publicLink)
	await expect(page.getByRole('alert')).toContainText('could not answer')
	await touchTap(page.getByRole('button', { name: 'Try again' }))
	// The second failure puts the key in its failure state, not "saved".
	const failed = page.locator('button.key.err')
	await expect(failed).toBeVisible()
	await expect(failed).toHaveAttribute('aria-label', 'Failed')

	// The same key can retry again and now reaches the respond form.
	await touchTap(failed)
	await expect(
		page.getByRole('button', { name: 'Send response' }),
	).toBeVisible()
	await expect(page.getByRole('alert')).toHaveCount(0)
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
		page.getByRole('heading', { name: 'Open the answer to your request' }),
	).toBeVisible()
})

test('a broken fragment shows the broken-link state', async ({ page }) => {
	const { publicLink } = await createRequest(page)
	const base = publicLink.split('#')[0]
	// A short fragment cannot be a suite 2 fragment.
	await page.goto(`${base}#2.aabbcc`)
	await expect(
		page.getByRole('heading', { name: 'This request is not available' }),
	).toBeVisible()
	// No fragment at all is a reload: the link itself is still good.
	await page.goto(base)
	await expect(
		page.getByRole('heading', { name: 'Open the link again' }),
	).toBeVisible()
})

test('the open page makes no API call before the reveal click', async ({
	page,
}) => {
	const { privateLink } = await createRequest(page)
	const calls = apiCalls(page)
	await page.goto(privateLink)
	await expect(
		page.getByRole('button', { name: 'See if there is an answer' }),
	).toBeVisible()
	expect(calls).toEqual([])
})

test('the private link before an answer says so and can check again', async ({
	page,
	browser,
	csp,
}) => {
	const { publicLink, privateLink } = await createRequest(page)
	const calls = apiCalls(page)
	await page.goto(privateLink)
	await expect(
		page.getByRole('heading', { name: 'Open the answer to your request' }),
	).toBeVisible()
	await expect(page.locator('main')).toContainText('If someone has answered')
	expect(calls, 'still nothing is fetched before a press').toEqual([])

	await touchTap(
		page.getByRole('button', { name: 'See if there is an answer' }),
	)
	await expect(
		page.getByRole('heading', { name: 'This answer is not available' }),
	).toBeVisible()
	await expect(page.locator('main')).toContainText(
		'It may not have been answered yet.',
	)
	const check = page.getByRole('button', { name: 'Check again' })
	await expect(check).toBeVisible()
	await touchTap(check)
	await expect(
		page.getByRole('heading', { name: 'This answer is not available' }),
	).toBeVisible()

	const senderContext = await csp.context(browser)
	const sender = await senderContext.newPage()
	await sender.goto(publicLink)
	await sender.getByLabel('Secret', { exact: true }).fill('late answer')
	await touchTap(sender.getByRole('button', { name: 'Send response' }))
	await expect(sender.getByRole('heading', { name: 'Sent' })).toBeVisible()
	await senderContext.close()

	await touchTap(page.getByRole('button', { name: 'Check again' }))
	await expect(page.locator('.answer-box .real')).toHaveText('late answer')
})

test('the private link without its fragment cannot open anything', async ({
	page,
}) => {
	const { privateLink } = await createRequest(page)
	const base = privateLink.split('#')[0]
	await page.goto(base)
	await expect(
		page.getByRole('heading', { name: 'Open the link again' }),
	).toBeVisible()
})

test('respond with text and two files, open and download the same bytes', async ({
	page,
	browser,
	csp,
}) => {
	// Two encrypted uploads, a post-quantum seal and two verified downloads:
	// the slowest test in the suite on a loaded runner.
	test.slow()
	const { publicLink, privateLink } = await createRequest(page)

	const file1 = 'first response file content'
	const file2 = 'second response file, a bit longer than the first one'
	const senderContext = await csp.context(browser)
	const sender = await senderContext.newPage()
	await sender.goto(publicLink)
	// The file limits arrive from the server before the attach control.
	await expect(sender.getByRole('button', { name: 'Add files' })).toBeVisible({
		timeout: 5000,
	})
	await sender.locator('#attach-input').setInputFiles([
		{
			name: 'answer1.txt',
			mimeType: 'text/plain',
			buffer: Buffer.from(file1),
		},
		{
			name: 'answer2.txt',
			mimeType: 'text/plain',
			buffer: Buffer.from(file2),
		},
	])
	await expect(
		sender.locator('.fname', { hasText: 'answer1.txt' }),
	).toBeVisible()
	await sender
		.getByLabel('Secret', { exact: true })
		.fill('the files you asked for')
	await touchTap(sender.getByRole('button', { name: 'Send response' }))
	await expect(sender.getByRole('heading', { name: 'Sent' })).toBeVisible({
		timeout: 20000,
	})
	await senderContext.close()

	// First write wins with files too: the public link is gone for anyone else.
	const secondContext = await csp.context(browser)
	const second = await secondContext.newPage()
	await second.goto(publicLink)
	await expect(
		second.getByRole('heading', { name: 'This request is not available' }),
	).toBeVisible()
	await secondContext.close()

	// The requester opens the private link and downloads both files.
	const openerContext = await csp.context(browser)
	const opener = await openerContext.newPage()
	await opener.goto(privateLink)
	await touchTap(
		opener.getByRole('button', { name: 'See if there is an answer' }),
	)
	await expect(opener.locator('.answer-box .real')).toHaveText(
		'the files you asked for',
	)
	await expect(
		opener.locator('.fname', { hasText: 'answer1.txt' }),
	).toBeVisible()
	await expect(
		opener.locator('.fname', { hasText: 'answer2.txt' }),
	).toBeVisible()

	const download1 = opener.waitForEvent('download')
	await touchTap(opener.getByRole('button', { name: /Download answer1\.txt/ }))
	const dl1 = await download1
	expect(fs.readFileSync(await dl1.path(), 'utf-8')).toBe(file1)

	const download2 = opener.waitForEvent('download')
	await touchTap(opener.getByRole('button', { name: /Download answer2\.txt/ }))
	const dl2 = await download2
	expect(fs.readFileSync(await dl2.path(), 'utf-8')).toBe(file2)

	// One view: the answer is gone after it was opened.
	await opener.goto(privateLink)
	await touchTap(
		opener.getByRole('button', { name: 'See if there is an answer' }),
	)
	await expect(
		opener.getByRole('heading', { name: 'This answer is not available' }),
	).toBeVisible()
	await openerContext.close()
})

test('file-only response works (no text)', async ({ page, browser, csp }) => {
	const { publicLink, privateLink } = await createRequest(page)
	const content = 'file-only response content'

	const senderContext = await csp.context(browser)
	const sender = await senderContext.newPage()
	await sender.goto(publicLink)
	await expect(sender.getByRole('button', { name: 'Add files' })).toBeVisible({
		timeout: 5000,
	})
	await sender.locator('#attach-input').setInputFiles([
		{
			name: 'only.txt',
			mimeType: 'text/plain',
			buffer: Buffer.from(content),
		},
	])
	// No text entered: the button is still enabled with a file attached.
	await expect(
		sender.getByRole('button', { name: 'Send response' }),
	).toBeEnabled()
	await touchTap(sender.getByRole('button', { name: 'Send response' }))
	await expect(sender.getByRole('heading', { name: 'Sent' })).toBeVisible({
		timeout: 20000,
	})
	await senderContext.close()

	const openerContext = await csp.context(browser)
	const opener = await openerContext.newPage()
	await opener.goto(privateLink)
	await touchTap(
		opener.getByRole('button', { name: 'See if there is an answer' }),
	)
	// The {#if answer} guard hides the text block; the file list remains.
	await expect(opener.locator('.answer-box .real')).not.toBeVisible()
	await expect(opener.locator('.fname', { hasText: 'only.txt' })).toBeVisible()

	const download = opener.waitForEvent('download')
	await touchTap(opener.getByRole('button', { name: /Download only\.txt/ }))
	const dl = await download
	expect(fs.readFileSync(await dl.path(), 'utf-8')).toBe(content)
	await openerContext.close()
})

/**
 * Response files travel through the same chunked stream as secret files
 * (spec §3.6, §4.3), so an answer of several 1 MiB chunks only decrypts if
 * every chunk is read whole from the many values the download body delivers.
 */
test('a multi-chunk response file opens byte for byte', async ({
	page,
	browser,
	csp,
}) => {
	test.slow()
	const { publicLink, privateLink } = await createRequest(page)

	// 2.75 MiB: three chunks at the 1 MiB chunk size, with the last one short.
	const content = crypto.randomBytes(Math.round(2.75 * 1024 * 1024))
	const senderContext = await csp.context(browser)
	const sender = await senderContext.newPage()
	await sender.goto(publicLink)
	await expect(sender.getByRole('button', { name: 'Add files' })).toBeVisible({
		timeout: 5000,
	})
	await sender.locator('#attach-input').setInputFiles([
		{
			name: 'answer.bin',
			mimeType: 'application/octet-stream',
			buffer: content,
		},
	])
	await expect(
		sender.locator('.fname', { hasText: 'answer.bin' }),
	).toBeVisible()
	await touchTap(sender.getByRole('button', { name: 'Send response' }))
	await expect(sender.getByRole('heading', { name: 'Sent' })).toBeVisible({
		timeout: 60000,
	})
	await senderContext.close()

	const openerContext = await csp.context(browser)
	const opener = await openerContext.newPage()
	await opener.goto(privateLink)
	await touchTap(
		opener.getByRole('button', { name: 'See if there is an answer' }),
	)
	await expect(
		opener.locator('.fname', { hasText: 'answer.bin' }),
	).toBeVisible()

	const download = opener.waitForEvent('download')
	await touchTap(opener.getByRole('button', { name: /Download answer\.bin/ }))
	const got = fs.readFileSync(await (await download).path())
	expect(got.length).toBe(content.length)
	expect(got.equals(content)).toBe(true)
	await openerContext.close()
})
