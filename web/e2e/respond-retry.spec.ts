import type { Page, Request } from '@playwright/test'
import { expect, test } from './fixtures.ts'
import { createRequest } from './forms.ts'
import { touchTap } from './touch.ts'

/**
 * A response with files claims the request first (spec §4.3), so a send that
 * fails later has to go on under that same claim. Claiming again would be
 * refused, and the typed answer would be lost.
 */

const FILES = ['one', 'two'].map((name) => ({
	name: `${name}.txt`,
	mimeType: 'text/plain',
	buffer: Buffer.from(`content of ${name}`),
}))

const field = (page: Page) => page.getByLabel('Secret', { exact: true })
const sendKey = (page: Page) =>
	page.getByRole('button', { name: 'Send response' })
const retryKey = (page: Page) => page.getByRole('button', { name: 'Try again' })

/** draft opens the public link and fills in an answer with two files. */
async function draft(page: Page, publicLink: string) {
	await page.goto(publicLink)
	await expect(page.getByRole('button', { name: 'Add files' })).toBeVisible()
	await page.locator('#attach-input').setInputFiles(FILES)
	await field(page).fill('typed by hand')
}

/** calls records the writes the page sends, in order. */
function calls(page: Page): Request[] {
	const seen: Request[] = []
	page.on('request', (r) => {
		if (r.url().includes('/response') && r.method() !== 'GET') seen.push(r)
	})
	return seen
}

const isFile = (r: Request) => r.url().includes('/response/files/')
const isClaim = (r: Request) => r.method() === 'POST'
const isComplete = (r: Request) => r.url().endsWith('/response/complete')

test('a failed upload goes on where it stopped', async ({ page }) => {
	// The download round trip decrypts both files; under parallel workers the
	// default 30 s budget was tight.
	test.setTimeout(120_000)
	const { publicLink, privateLink } = await createRequest(page)
	await draft(page, publicLink)
	const seen = calls(page)
	let uploads = 0
	await page.route('**/response/files/*', async (route) => {
		uploads++
		if (uploads === 2) await route.abort('connectionreset')
		else await route.fallback()
	})
	let completes = 0
	await page.route('**/response/complete', async (route) => {
		completes++
		if (completes === 1) await route.abort('connectionreset')
		else await route.fallback()
	})

	await touchTap(sendKey(page))
	await expect(page.getByRole('alert')).toContainText('No answer')
	// The draft is still on screen, and fixed: what is already uploaded and
	// the envelope belong together.
	await expect(field(page)).toHaveValue('typed by hand')
	await expect(field(page)).not.toBeEditable()
	await expect(page.locator('.fname')).toHaveCount(2)

	await touchTap(retryKey(page))
	await expect.poll(() => completes).toBe(1)
	await expect(page.getByRole('alert')).toContainText('No answer')
	await touchTap(page.locator('button.key.err'))
	await expect(page.getByRole('heading', { name: 'Sent' })).toBeVisible()

	// One claim, and the file that had arrived was not sent again.
	expect(seen.filter(isClaim)).toHaveLength(1)
	const puts = seen.filter(isFile).map((r) => r.url())
	expect(puts).toHaveLength(3)
	expect(puts[2]).toBe(puts[1])
	// The very same envelope both times: never a second one under its key.
	const envelopes = seen.filter(isComplete).map((r) => r.postData())
	expect(envelopes).toHaveLength(2)
	expect(envelopes[1]).toBe(envelopes[0])

	await page.goto(privateLink)
	await touchTap(page.getByRole('button', { name: 'Open the answer' }))
	await expect(page.locator('.answer-box .real')).toHaveText('typed by hand')
	for (const f of FILES) {
		const download = page.waitForEvent('download')
		await touchTap(page.getByRole('button', { name: `Download ${f.name}` }))
		const stream = await (await download).createReadStream()
		const parts: Buffer[] = []
		for await (const part of stream) parts.push(part as Buffer)
		expect(Buffer.concat(parts).equals(f.buffer)).toBe(true)
	}
})

test('a file that arrived without a reply is not stored twice', async ({
	page,
	browserName,
}) => {
	test.setTimeout(120_000)
	const { publicLink, privateLink } = await createRequest(page)
	// WebKit drops the Blob body when route.fetch() forwards an intercepted
	// request. Keep a copy of the encrypted upload body from the page so the
	// test can hand it to route.fetch() explicitly there.
	if (browserName === 'webkit') {
		await page.addInitScript(() => {
			const original = window.fetch.bind(window)
			const bodies = new Map<string, string>()
			;(
				window as unknown as { __uploadBodies: Map<string, string> }
			).__uploadBodies = bodies
			window.fetch = async (input, init) => {
				const raw =
					typeof input === 'string'
						? input
						: input instanceof URL
							? input.href
							: input.url
				const body = init?.body
				if (
					init?.method === 'PUT' &&
					raw.includes('/response/files/') &&
					body instanceof Blob
				) {
					const bytes = new Uint8Array(await body.arrayBuffer())
					let binary = ''
					for (const byte of bytes) binary += String.fromCharCode(byte)
					bodies.set(new URL(raw, location.href).pathname, btoa(binary))
				}
				return original(input, init)
			}
		})
	}
	await draft(page, publicLink)
	const seen = calls(page)
	let uploads = 0
	await page.route('**/response/files/*', async (route) => {
		uploads++
		// The first file reaches the server and its reply is lost. The second
		// try meets an upload the server still reads, the third goes through.
		if (uploads === 1) {
			const request = route.request()
			const body =
				browserName === 'webkit'
					? Buffer.from(
							await page.evaluate((path) => {
								const bodies = (
									window as unknown as {
										__uploadBodies?: Map<string, string>
									}
								).__uploadBodies
								return bodies?.get(path) ?? ''
							}, new URL(request.url()).pathname),
							'base64',
						)
					: undefined
			expect(
				(await route.fetch(body ? { postData: body } : undefined)).status(),
			).toBe(204)
			await route.abort('connectionreset')
		} else if (uploads === 2) {
			await route.fulfill({ status: 429, headers: { 'Retry-After': '20' } })
		} else await route.fallback()
	})
	await touchTap(sendKey(page))
	await expect(page.getByRole('alert')).toContainText('No answer')
	await touchTap(retryKey(page))
	await expect(page.getByRole('alert')).toContainText('20')
	await touchTap(page.locator('button.key.err'))
	await expect(page.getByRole('heading', { name: 'Sent' })).toBeVisible()
	expect(seen.filter(isClaim)).toHaveLength(1)

	// The blob of the first try, under its own nonce, still opens.
	await page.goto(privateLink)
	await touchTap(page.getByRole('button', { name: 'Open the answer' }))
	for (const f of FILES) {
		const download = page.waitForEvent('download')
		await touchTap(page.getByRole('button', { name: `Download ${f.name}` }))
		const stream = await (await download).createReadStream()
		const parts: Buffer[] = []
		for await (const part of stream) parts.push(part as Buffer)
		expect(Buffer.concat(parts).equals(f.buffer)).toBe(true)
	}
})

test('a lapsed claim starts over with new file ids', async ({ page }) => {
	const { publicLink } = await createRequest(page)
	await draft(page, publicLink)
	const seen = calls(page)
	// A fake server: the first claim lapses after one failed upload.
	let claims = 0
	await page.route('**/api/requests/*/response', async (route) => {
		claims++
		await route.fulfill({
			status: 200,
			contentType: 'application/json',
			body: JSON.stringify({
				upload_token: Buffer.alloc(32, claims).toString('base64url'),
				expires_at: new Date(Date.now() + 900_000).toISOString(),
			}),
		})
	})
	let uploads = 0
	await page.route('**/response/files/*', async (route) => {
		uploads++
		await route.fulfill({
			status: uploads === 1 ? 503 : uploads === 2 ? 404 : 204,
		})
	})
	await page.route('**/response/complete', (route) =>
		route.fulfill({ status: 204 }),
	)

	await touchTap(sendKey(page))
	await expect(page.getByRole('alert')).toContainText('could not answer')
	await touchTap(retryKey(page))
	await expect(page.getByRole('heading', { name: 'Sent' })).toBeVisible()

	const ids = seen
		.filter(isClaim)
		.map((r) =>
			(r.postDataJSON() as { files: { file_id: string }[] }).files.map(
				(f) => f.file_id,
			),
		)
	expect(ids).toHaveLength(2)
	expect(new Set(ids.flat()).size).toBe(4)
})

test('a refused answer stays on the page', async ({ page, browser, csp }) => {
	const { publicLink } = await createRequest(page)
	await page.goto(publicLink)
	await field(page).fill('second, but not lost')
	// Someone else answers first.
	const other = await (await csp.context(browser)).newPage()
	await other.goto(publicLink)
	await field(other).fill('first')
	await touchTap(sendKey(other))
	await expect(other.getByRole('heading', { name: 'Sent' })).toBeVisible()
	await other.context().close()

	await touchTap(sendKey(page))
	await expect(page.getByRole('alert')).toContainText('answered already')
	await expect(field(page)).toHaveValue('second, but not lost')
})

test('an answer that arrived without a reply is not called lost', async ({
	page,
}) => {
	const { publicLink } = await createRequest(page)
	await page.goto(publicLink)
	await field(page).fill('arrived after all')
	let first = true
	await page.route('**/api/requests/*/response', async (route) => {
		if (!first) return route.fallback()
		first = false
		await route.fetch()
		await route.abort('connectionreset')
	})
	await touchTap(sendKey(page))
	await expect(page.getByRole('alert')).toContainText('No answer')
	await touchTap(retryKey(page))
	await expect(page.getByRole('alert')).toContainText('may have arrived')
	await expect(field(page)).toHaveValue('arrived after all')
})

test('a claim whose reply was lost says how long to wait', async ({ page }) => {
	const { publicLink } = await createRequest(page)
	await draft(page, publicLink)
	let first = true
	await page.route('**/api/requests/*/response', async (route) => {
		if (!first) return route.fallback()
		first = false
		await route.fetch()
		await route.abort('connectionreset')
	})
	await touchTap(sendKey(page))
	await expect(page.getByRole('alert')).toContainText('No answer')
	await touchTap(retryKey(page))
	await expect(page.getByRole('alert')).toContainText('2 minutes')
	await expect(field(page)).toHaveValue('typed by hand')
})

test('a file that went away mid-send gives the draft back', async ({
	page,
}) => {
	const { publicLink } = await createRequest(page)
	await draft(page, publicLink)
	await page.evaluate(() => {
		// The second file can no longer be read in full, as when it is edited
		// or deleted after it was picked.
		// oxlint-disable-next-line typescript/unbound-method -- the patched method calls it with its own `this`.
		const read = File.prototype.arrayBuffer
		File.prototype.arrayBuffer = function () {
			return this.name === 'two.txt'
				? Promise.reject(new DOMException('gone', 'NotReadableError'))
				: read.call(this)
		}
	})
	await touchTap(sendKey(page))
	await expect(page.getByRole('alert')).toContainText('could not be sent')
	await expect(field(page)).toBeEditable()
	await touchTap(page.getByRole('button', { name: 'Remove two.txt' }))
	// Editing the draft cleared the old error and the failed key.
	await expect(page.getByRole('alert')).toHaveCount(0)
	await expect(page.locator('button.key.retry')).toHaveCount(0)
	await expect(sendKey(page)).toHaveAttribute('aria-label', 'Send response')
	await touchTap(sendKey(page))
	// The claim of the first try is still there.
	await expect(page.getByRole('alert')).toContainText('2 minutes')
	await expect(field(page)).toHaveValue('typed by hand')
})
