import type { Page } from '@playwright/test'
import { BRAND_PRESET_SEEDS } from '../src/lib/theme/presets.ts'
import { computedContrast } from './contrast.ts'
import { expect, test } from './fixtures.ts'
import { createRequest, createSecret } from './forms.ts'
import { touchTap } from './touch.ts'

/** Small things that moved, sat apart or said less than another page. */

async function box(page: Page, selector: string) {
	const b = await page.locator(selector).first().boundingBox()
	if (!b) throw new Error(`no box for ${selector}`)
	return b
}

test('opening the QR code leaves the email link where it was', async ({
	page,
}) => {
	await page.setViewportSize({ width: 1280, height: 800 })
	await createSecret(page, 'qr row')
	// Wait for the card's entrance animation to finish: a half-settled scale
	// would move the row between the two measurements.
	await page.evaluate(async () => {
		const finite = document.getAnimations().filter((a) => {
			const end = a.effect?.getComputedTiming().endTime
			return end !== undefined && Number.isFinite(end)
		})
		await Promise.all(finite.map((a) => a.finished.catch(() => undefined)))
	})
	const mail = '.share a.cta'
	const before = await box(page, mail)
	const row = await box(page, '#qr-link > summary')
	// Closed, the two controls share one line.
	expect(
		Math.abs(before.y + before.height / 2 - (row.y + row.height / 2)),
	).toBeLessThan(2)
	await page.locator('#qr-link > summary').click()
	await expect(page.getByTestId('qr-code')).toBeVisible()
	expect(Math.abs((await box(page, mail)).y - before.y)).toBeLessThan(2)
})

test('the shortcut sits centred under the send key', async ({ page }) => {
	test.skip(test.info().project.name === 'mobile', 'hidden without a keyboard')
	const { publicLink } = await createRequest(page)
	await page.goto(publicLink)
	await expect(page.locator('#respond-shortcut')).toBeVisible()
	// The key spans the card with its label in the middle: the hint is
	// centred under it at every width.
	for (const width of [1280, 390]) {
		await page.setViewportSize({ width, height: 800 })
		await expect
			.poll(
				() =>
					page.evaluate(() => {
						const hint = document.querySelector('#respond-shortcut')
						const key = document.querySelector(
							'[data-testid="send-submit"] button.key',
						)
						if (!hint || !key) return Number.NaN
						const text = document.createRange()
						text.selectNodeContents(hint)
						const middle = (r: DOMRect) => r.left + r.width / 2
						return Math.abs(
							middle(text.getBoundingClientRect()) -
								middle(key.getBoundingClientRect()),
						)
					}),
				{ message: `the hint is centred under the key at ${width}px` },
			)
			.toBeLessThan(2)
	}
})

test('recent says what the manage page says, and keeps the focus', async ({
	page,
}) => {
	test.slow()
	const read = await createSecret(page, 'read me')
	await touchTap(page.getByRole('checkbox', { name: 'Remember' }))
	await createSecret(page, 'keep me')
	await touchTap(page.getByRole('checkbox', { name: 'Remember' }))
	await page.goto(read.link)
	await touchTap(page.getByRole('button', { name: 'Reveal secret' }))
	await expect(
		page.getByRole('heading', { name: 'Here is your secret' }),
	).toBeVisible()

	await page.goto('/recent')
	await expect(page.getByText('Opened · can no longer be opened')).toBeVisible()
	const removes = page.getByRole('button', {
		name: /^Remove link \d+, created/,
	})
	await expect(removes).toHaveCount(2)
	await removes.first().focus()
	await page.keyboard.press('Enter')
	await expect(removes).toHaveCount(1)
	await expect(removes).toBeFocused()
	await page.keyboard.press('Enter')
	await expect(removes).toHaveCount(0)
	await expect(
		page.getByRole('heading', { name: 'Recent links on this device' }),
	).toBeFocused()
})

test('each recent row shows its status as it arrives', async ({ page }) => {
	const older = await createSecret(page, 'older row')
	await touchTap(page.getByRole('checkbox', { name: 'Remember' }))
	const newer = await createSecret(page, 'newer row')
	await touchTap(page.getByRole('checkbox', { name: 'Remember' }))
	const olderId = new URL(older.manage).pathname.split('/')[2]

	let release = () => {}
	const gate = new Promise<void>((resolve) => {
		release = resolve
	})
	await page.route('**/api/secrets/*/status', async (route) => {
		const path = new URL(route.request().url()).pathname
		if (path.includes(`/secrets/${olderId}/`)) await gate
		await route.fallback().catch(() => {})
	})

	await page.goto('/recent')
	const rows = page.locator('li.row')
	await expect(rows).toHaveCount(2)
	// The newest row answers first: it says its state while the older call waits.
	await expect(rows.nth(0).locator('.badge')).toHaveText('Not opened yet')
	await expect(rows.nth(1).locator('.badge')).toHaveText('Checking the link…')
	await expect(page.locator('ul.list')).toHaveAttribute('aria-busy', 'true')
	release()
	await expect(rows.nth(1).locator('.badge')).toHaveText('Not opened yet')
	await expect(page.locator('ul.list')).toHaveAttribute('aria-busy', 'false')
	expect(newer.manage).toContain('/manage#1.')
})

test('the remember checkbox is square and its outline clears 3:1 in every theme', async ({
	page,
}) => {
	test.slow()
	test.skip(
		test.info().project.name !== 'chromium',
		'one viewport covers every theme',
	)
	await page.setViewportSize({ width: 1280, height: 900 })
	await page.goto('/')
	for (const [preset, seed] of Object.entries(BRAND_PRESET_SEEDS)) {
		for (const style of ['neutral', 'material']) {
			for (const mode of ['light', 'dark']) {
				await page.evaluate(
					(choice) => localStorage.setItem('sealbox.theme', choice),
					JSON.stringify({ seed, mode, style }),
				)
				await createSecret(page, `remember ${preset} ${style} ${mode}`)
				await expect
					.poll(() =>
						page.evaluate(() =>
							getComputedStyle(document.documentElement)
								.getPropertyValue('--theme-seed')
								.trim(),
						),
					)
					.toBe(seed)
				const box = page.getByRole('checkbox', { name: 'Remember' })
				const look = await box.evaluate((el) => {
					const style = getComputedStyle(el)
					const rect = el.getBoundingClientRect()
					const card = getComputedStyle(
						el.closest('.card') as Element,
					).backgroundColor
					return {
						width: rect.width,
						height: rect.height,
						radius: Number.parseFloat(style.borderRadius),
						border: style.borderTopColor,
						card,
					}
				})
				expect(look.width, `${preset} ${style} ${mode} width`).toBeCloseTo(
					look.height,
					0,
				)
				expect(
					look.radius,
					`${preset} ${style} ${mode} square corners`,
				).toBeLessThanOrEqual(6)
				const contrast = await computedContrast(page, look.border, look.card)
				expect(
					contrast,
					`${preset} ${style} ${mode} checkbox outline ${look.border} on ${look.card}`,
				).toBeGreaterThanOrEqual(3)
			}
		}
	}
})

test('the password switch opens the field at once and says why Create is disabled', async ({
	page,
}) => {
	await page.goto('/')
	await page.getByLabel('Secret', { exact: true }).fill('with a password')
	await touchTap(page.getByRole('checkbox', { name: 'Password (optional)' }))
	const field = page.locator('.pw')
	await expect(field.locator('.px')).toHaveClass(/\bopen\b/)
	await expect(page.getByLabel('Password', { exact: true })).toBeFocused()
	await expect(field.locator('.px .l')).toBeHidden()
	const create = page.getByRole('button', { name: 'Create link' })
	await expect(create).toBeDisabled()
	await expect(field.getByText('Enter a password')).toBeVisible()
	await page.getByLabel('Password', { exact: true }).fill('correct horse')
	await expect(create).toBeEnabled()
	await expect(field.getByText('Enter a password')).toHaveCount(0)
})

test('German keyboard hints say Strg', async ({ page }) => {
	await page.addInitScript(() => localStorage.setItem('sealbox.lang', 'de'))
	await page.goto('/')
	await expect(page.locator('.shortcut')).toContainText('Strg Enter')
})

test('the ready card names the two links apart', async ({ page }) => {
	await createSecret(page, 'two labels')
	await expect(page.getByLabel('Link to send', { exact: true })).toBeVisible()
	await expect(
		page.getByLabel('Private link for you', { exact: true }),
	).toBeVisible()
})

test('a deleted secret no longer shows views left', async ({ page }) => {
	const { manage } = await createSecret(page, 'deleted views', {
		views: '3 times',
	})
	await page.goto(manage)
	await expect(page.getByText('3 / 3')).toBeVisible()
	await touchTap(page.getByRole('button', { name: 'Delete secret now' }))
	const hold = page.getByRole('button', {
		name: /Hold to delete permanently/,
	})
	await expect(hold).toBeFocused()
	await page.keyboard.down('Space')
	await page.waitForTimeout(2200)
	await page.keyboard.up('Space')
	await expect(page.locator('.badge[data-state="burned"]')).toBeVisible()
	await expect(page.locator('dt', { hasText: 'Views left' })).toHaveCount(0)
	await expect(page.getByText('3 / 3')).toHaveCount(0)
})

test('an unknown address shows a card with a link home and no URL', async ({
	page,
}) => {
	await page.goto('/no-such-page/secret-token-42')
	await expect(
		page.getByRole('heading', { name: 'Page not found' }),
	).toBeVisible()
	await expect(page).toHaveTitle(/Page not found · /)
	await expect(page.locator('main')).toContainText(
		'There is no page at this address.',
	)
	await expect(page.locator('main')).not.toContainText('secret-token-42')
	await expect(page.locator('main')).not.toContainText('404')
	const home = page.getByRole('link', { name: 'Go to the home page' })
	await expect(home).toHaveAttribute('href', '/')
	await touchTap(home)
	await expect(
		page.getByRole('heading', { name: 'Share a secret' }),
	).toBeVisible()
})

test('create and send errors say what happened and clear on edit', async ({
	page,
}) => {
	await page.goto('/')
	await page.route('**/api/secrets', (route) =>
		route.abort('internetdisconnected'),
	)
	const secret = page.getByLabel('Secret', { exact: true })
	await secret.fill('offline draft')
	await touchTap(page.getByRole('button', { name: 'Create link' }))
	await expect(page.getByRole('alert')).toContainText(
		'No answer from the server',
	)
	await expect(page.locator('.key.retry')).toBeVisible()
	await secret.fill('offline draft edited')
	await expect(page.getByRole('alert')).toHaveCount(0)
	await expect(page.locator('.key.retry')).toHaveCount(0)

	await page.unroute('**/api/secrets')
	await page.route('**/api/secrets', (route) => route.fulfill({ status: 503 }))
	await touchTap(page.getByRole('button', { name: 'Create link' }))
	await expect(page.getByRole('alert')).toContainText(
		'The service could not answer',
	)
	await page.unroute('**/api/secrets')

	const { publicLink } = await createRequest(page)
	await page.goto(publicLink)
	await page.route('**/api/requests/*/response', (route) =>
		route.fulfill({ status: 503 }),
	)
	await secret.fill('answer draft')
	await touchTap(page.getByRole('button', { name: 'Send response' }))
	await expect(page.getByRole('alert')).toContainText(
		'The service could not answer',
	)
	await secret.fill('answer draft edited')
	await expect(page.getByRole('alert')).toHaveCount(0)
	await expect(page.locator('.key.retry')).toHaveCount(0)
})

test('a failed create and a failed send keep the focus on their key', async ({
	page,
}) => {
	await page.route('**/api/secrets', (route) => route.fulfill({ status: 503 }))
	await page.goto('/')
	await page.getByLabel('Secret', { exact: true }).fill('retry focus')
	await touchTap(page.getByRole('button', { name: 'Create link' }))
	const createRetry = page.locator(
		'[data-testid="create-submit"] button.key:not(.retry)',
	)
	await expect(createRetry).toBeVisible()
	await expect(createRetry).toBeFocused()
	await page.unroute('**/api/secrets')

	const { publicLink } = await createRequest(page)
	await page.goto(publicLink)
	await page.route('**/api/requests/*/response', (route) =>
		route.fulfill({ status: 503 }),
	)
	await page.getByLabel('Secret', { exact: true }).fill('send retry focus')
	await touchTap(page.getByRole('button', { name: 'Send response' }))
	const sendRetry = page.locator(
		'[data-testid="send-submit"] button.key:not(.retry)',
	)
	await expect(sendRetry).toBeVisible()
	await expect(sendRetry).toBeFocused()
})

test('a rate limit wait of a minute or more is written in minutes', async ({
	page,
}) => {
	await page.goto('/')
	await page.route('**/api/secrets', (route) =>
		route.fulfill({ status: 429, headers: { 'Retry-After': '2596' } }),
	)
	await page.getByLabel('Secret', { exact: true }).fill('wait')
	await touchTap(page.getByRole('button', { name: 'Create link' }))
	const alert = page.getByRole('alert')
	await expect(alert).toContainText('about 43 minutes')
	await expect(alert).not.toContainText('2596')
})

test('a password-protected link says so and resets with the form', async ({
	page,
}) => {
	page.on('dialog', (dialog) => dialog.accept())
	await page.goto('/')
	await page.getByLabel('Secret', { exact: true }).fill('guarded')
	await touchTap(page.getByRole('checkbox', { name: 'Password (optional)' }))
	await page.getByLabel('Password', { exact: true }).fill('hunter2')
	await touchTap(page.getByRole('button', { name: 'Create link' }))
	await expect(
		page.getByRole('heading', { name: 'Your link is ready' }),
	).toBeVisible()
	await expect(page.locator('main')).toContainText(
		'Whoever has this link and the password can open the secret',
	)
	await expect(page.locator('main')).toContainText(
		'Send the password another way; it is not shown here anymore.',
	)
	await expect(page.locator('main')).not.toContainText('hunter2')
	const href = await page
		.getByRole('link', { name: 'Send by email' })
		.getAttribute('href')
	const params = new URLSearchParams(href?.slice('mailto:?'.length) ?? '')
	expect(params.get('body')).toContain(
		'It will ask for a password, which I am sending you separately.',
	)

	await touchTap(page.getByRole('button', { name: 'Share another secret' }))
	await expect(
		page.getByRole('heading', { name: 'Share a secret' }),
	).toBeVisible()
	await page.getByLabel('Secret', { exact: true }).fill('plain')
	await touchTap(page.getByRole('button', { name: 'Create link' }))
	await expect(
		page.getByRole('heading', { name: 'Your link is ready' }),
	).toBeVisible()
	await expect(page.locator('main')).toContainText(
		'Anyone with this link can open the secret',
	)
	await expect(page.locator('main')).not.toContainText(
		'Send the password another way',
	)
})

test('a pasted link gives the key only for this secret and never leaks it', async ({
	page,
}) => {
	const first = await createSecret(page, 'first secret')
	const second = await createSecret(page, 'second secret')
	const base = first.link.split('#')[0] ?? ''
	const key = first.link.split('#1.')[1] ?? ''
	const otherKey = second.link.split('#1.')[1] ?? ''
	const calls: string[] = []
	const consoles: string[] = []
	page.on('request', (req) => {
		calls.push(
			`${req.url()}\n${JSON.stringify(req.headers())}\n${req.postData() ?? ''}`,
		)
	})
	page.on('console', (msg) => consoles.push(msg.text()))

	await page.goto(base)
	await expect(
		page.getByRole('heading', { name: 'Someone shared a secret with you' }),
	).toBeVisible()
	await page.locator('#key').fill(second.link)
	await touchTap(page.getByRole('button', { name: 'Continue' }))
	await expect(page.getByRole('alert')).toContainText('another secret')
	expect(page.url()).not.toContain(otherKey)
	expect(page.url()).not.toContain('#')
	expect(calls.join('\n')).not.toContain(otherKey)
	expect(consoles.join('\n')).not.toContain(otherKey)

	await page.locator('#key').fill(first.link)
	await touchTap(page.getByRole('button', { name: 'Try again' }))
	await expect(
		page.getByRole('button', { name: 'Reveal secret' }),
	).toBeVisible()
	expect(page.url()).not.toContain(key)
	expect(page.url()).not.toContain('#')
	expect(calls.join('\n')).not.toContain(key)
	expect(consoles.join('\n')).not.toContain(key)
	await touchTap(page.getByRole('button', { name: 'Reveal secret' }))
	await expect(page.locator('.secret-box .real')).toHaveText('first secret')
})

test('before reveal the secret page names its files and their rough total size', async ({
	page,
}) => {
	const { link } = await createSecret(page, 'files incoming', {
		files: [
			{ name: 'one.txt', mimeType: 'text/plain', buffer: Buffer.alloc(100) },
			{ name: 'two.txt', mimeType: 'text/plain', buffer: Buffer.alloc(200) },
		],
	})
	await page.goto(link)
	await expect(
		page.getByText(/Includes 2 files, about .* in total\./),
	).toBeVisible()
	await touchTap(page.getByRole('button', { name: 'Reveal secret' }))
	await expect(page.locator('.file')).toHaveCount(2)
})

test('the answer page repeats the file notice when meta is loaded, with no extra request before it', async ({
	page,
	browser,
	csp,
}) => {
	test.slow()
	const { publicLink, privateLink } = await createRequest(page)
	const senderContext = await csp.context(browser)
	const sender = await senderContext.newPage()
	await sender.goto(publicLink)
	await expect(sender.getByRole('button', { name: 'Add files' })).toBeVisible({
		timeout: 5000,
	})
	await sender.locator('#attach-input').setInputFiles([
		{ name: 'one.txt', mimeType: 'text/plain', buffer: Buffer.from('one') },
		{ name: 'two.txt', mimeType: 'text/plain', buffer: Buffer.from('two') },
	])
	await sender.getByLabel('Secret', { exact: true }).fill('answer with files')
	await touchTap(sender.getByRole('button', { name: 'Send response' }))
	await expect(sender.getByRole('heading', { name: 'Sent' })).toBeVisible({
		timeout: 20000,
	})
	await senderContext.close()

	let metas = 0
	page.on('request', (req) => {
		const path = new URL(req.url()).pathname
		if (/^\/api\/requests\/[^/]+\/response\/meta$/.test(path)) metas++
	})
	let firstRead = true
	await page.route('**/api/requests/*/read', async (route) => {
		if (firstRead) {
			firstRead = false
			await route.fulfill({
				status: 503,
				contentType: 'application/problem+json',
				body: JSON.stringify({ status: 503, title: 'Service Unavailable' }),
			})
			return
		}
		await route.continue()
	})

	await page.goto(privateLink)
	await expect(
		page.getByRole('button', { name: 'Open the answer' }),
	).toBeVisible()
	expect(metas, 'nothing is fetched before the reveal click').toBe(0)
	await expect(page.getByText(/Includes 2 files/)).toHaveCount(0)
	await touchTap(page.getByRole('button', { name: 'Open the answer' }))
	await expect(page.getByRole('alert')).toContainText('could not answer')
	expect(metas, 'the notice adds no meta request of its own').toBe(1)
	await expect(
		page.getByText(/Includes 2 files, about .* in total\./),
	).toBeVisible()
	await touchTap(page.getByRole('button', { name: 'Try again' }))
	await expect(
		page.getByRole('heading', { name: 'Here is your answer' }),
	).toBeVisible({ timeout: 20000 })
	await expect(page.locator('.file')).toHaveCount(2)
})
