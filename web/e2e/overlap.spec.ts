import { expect, type Page, test } from './fixtures.ts'
import { touchTap } from './touch.ts'

// Nothing may cover a control: an open list paints over whatever follows it
// on the page, and at rest no two controls share space.

const WIDTHS = [320, 390, 768, 1175]

// With reduced motion the lists open at once: the layout is what counts here,
// and waiting for some forty springs per test took minutes in CI.
test.use({ contextOptions: { reducedMotion: 'reduce' } })

/** FULL_INTRO_URL is the instance that serves SEALBOX_INTRO=full (the
 * extra port block starts at SEALBOX_E2E_PORT, see playwright.config.ts). */
const FULL_INTRO_URL = `http://127.0.0.1:${Number(process.env.SEALBOX_E2E_PORT ?? 18091) + 11}`

test.beforeEach(() => {
	test.skip(
		test.info().project.name !== 'chromium',
		'the walk sets its own widths',
	)
})

/** settle waits until no finite animation runs and no control or option moves
 * any more: aurora springs its lists from script, which getAnimations does not
 * report. It samples frames instead of awaiting `finished`, which never
 * resolves for an animation whose element goes away. */
async function settle(page: Page): Promise<void> {
	await page.evaluate(async () => {
		const moving = () =>
			document
				.getAnimations()
				.some(
					(a) =>
						a.playState === 'running' &&
						Number.isFinite(Number(a.effect?.getComputedTiming().endTime)),
				)
		const boxes = () =>
			[...document.querySelectorAll('button, input, [role="option"]')]
				.map((el) => {
					const r = el.getBoundingClientRect()
					return [r.x, r.y, r.width, r.height].map(Math.round).join()
				})
				.join(' ')
		const deadline = performance.now() + 5000
		let last = boxes()
		for (let still = 0; still < 4; ) {
			if (performance.now() > deadline)
				throw new Error('the page is still moving after 5 s')
			await new Promise(requestAnimationFrame)
			const now = boxes()
			still = now === last && !moving() ? still + 1 : 0
			last = now
		}
	})
}

/** coveredOptions names every option of the open list with a point that
 * belongs to something else, which is what the user would see and press. */
function coveredOptions(page: Page): Promise<string[]> {
	return page.getByRole('listbox').evaluate((list) => {
		const covered: string[] = []
		for (const option of list.querySelectorAll('[role="option"]')) {
			const r = option.getBoundingClientRect()
			const xs = [r.left + 4, r.left + r.width / 2, r.right - 4]
			const ys = [r.top + 4, r.top + r.height / 2, r.bottom - 4]
			for (const x of xs) {
				for (const y of ys) {
					const hit = document.elementFromPoint(x, y)
					if (hit && list.contains(hit)) continue
					covered.push(
						`"${option.textContent?.trim()}" under <${hit?.tagName.toLowerCase()} class="${hit?.className}"> ${hit?.textContent?.trim().slice(0, 30)}`,
					)
				}
			}
		}
		return [...new Set(covered)]
	})
}

/** checkLists opens every list on the page, one at a time. */
async function checkLists(page: Page, where: string): Promise<void> {
	const triggers = page.locator('button[aria-haspopup="listbox"]:visible')
	const count = await triggers.count()
	expect(count, `${where} has a list to open`).toBeGreaterThan(0)
	for (let i = 0; i < count; i++) {
		const trigger = triggers.nth(i)
		const name = await trigger.getAttribute('aria-label')
		await settle(page)
		await touchTap(trigger)
		await expect(page.getByRole('listbox')).toBeVisible()
		await settle(page)
		expect(
			await coveredOptions(page),
			`${where}: nothing covers the open list "${name}"`,
		).toEqual([])
		await page.keyboard.press('Escape')
		await expect(page.getByRole('listbox')).toHaveCount(0)
	}
}

/** layoutFaults lists what shares space, leaves its card or is cut off: the
 * controls and their frames against each other, every line of text against
 * every other line and every control, and all of it against the page. */
function layoutFaults(page: Page): Promise<string[]> {
	return page.evaluate(() => {
		type Box = { left: number; right: number; top: number; bottom: number }
		const faults = new Set<string>()
		const rect = (el: Element) => el.getBoundingClientRect()
		const hidden =
			'.sr-only, .sr, .measure, .skip-link, .code-box, [aria-hidden="true"]:not(.st, .ch, .l)'
		const visible = (el: Element) =>
			el.checkVisibility({ opacityProperty: true, visibilityProperty: true }) &&
			!el.closest(hidden)
		const group = (el: Element) =>
			el.closest('.px, button, a, label, summary') ?? el
		const name = (el: Element) =>
			`<${el.tagName.toLowerCase()}> "${(group(el).getAttribute('aria-label') ?? group(el).textContent ?? '').replace(/\s+/g, ' ').trim().slice(0, 40)}"`
		const meet = (a: Box, b: Box) =>
			Math.min(a.right, b.right) - Math.max(a.left, b.left) > 2 &&
			Math.min(a.bottom, b.bottom) - Math.max(a.top, b.top) > 2

		const controls = [
			...document.querySelectorAll(
				'.px > .tray, button, a[href], input, select, textarea, summary, .alert',
			),
		].filter((el) => visible(el) && rect(el).width > 2)
		controls.forEach((a, i) => {
			for (const b of controls.slice(i + 1)) {
				if (a.contains(b) || b.contains(a) || group(a) === group(b)) continue
				if (meet(rect(a), rect(b))) faults.add(`${name(a)} overlaps ${name(b)}`)
			}
			const card = a.closest('.card')
			if (!card) return
			if (
				rect(a).right > rect(card).right + 1 ||
				rect(a).left < rect(card).left - 1
			)
				faults.add(`${name(a)} leaves its card`)
		})

		const lines: { el: Element; box: Box }[] = []
		const walker = document.createTreeWalker(
			document.body,
			NodeFilter.SHOW_TEXT,
		)
		while (walker.nextNode()) {
			const el = walker.currentNode.parentElement
			if (!el || !walker.currentNode.textContent?.trim()) continue
			if (!visible(el) || el.closest('script, style, textarea, option'))
				continue
			const range = document.createRange()
			range.selectNodeContents(walker.currentNode)
			// An ellipsis cuts the text on purpose: only the painted part counts.
			const cut = getComputedStyle(el).textOverflow === 'ellipsis'
			for (const line of range.getClientRects()) {
				const box = {
					left: cut ? Math.max(line.left, rect(el).left) : line.left,
					right: cut ? Math.min(line.right, rect(el).right) : line.right,
					top: line.top,
					bottom: line.bottom,
				}
				if (box.right - box.left > 1) lines.push({ el, box })
			}
		}
		lines.forEach((a, i) => {
			if (a.box.left < -1 || a.box.right > window.innerWidth + 1)
				faults.add(`${name(a.el)} runs off the page`)
			for (const b of lines.slice(i + 1)) {
				if (group(a.el) !== group(b.el) && meet(a.box, b.box))
					faults.add(`${name(a.el)} overlaps ${name(b.el)}`)
			}
			for (const control of controls) {
				if (control.contains(a.el) || group(a.el) === group(control)) continue
				if (group(a.el).contains(control)) continue
				if (meet(a.box, rect(control)))
					faults.add(`${name(a.el)} overlaps ${name(control)}`)
			}
		})
		const page = document.scrollingElement
		if (page && page.scrollWidth > window.innerWidth)
			faults.add(`the page scrolls sideways: ${page.scrollWidth}px`)
		return [...faults]
	})
}

/** checkLayout asserts that nothing at rest shares space or overflows. */
async function checkLayout(page: Page, where: string): Promise<void> {
	await settle(page)
	expect(await layoutFaults(page), `${where}: layout faults`).toEqual([])
}

for (const width of WIDTHS) {
	test(`no control is covered at ${width}px`, async ({ page }) => {
		// Every list on five layouts of the form.
		test.setTimeout(90_000)
		// Tall enough to hold every page, so each option can be hit-tested.
		await page.setViewportSize({ width, height: 1800 })
		await page.goto('/')
		await expect(
			page.getByRole('heading', { name: 'Share a secret' }),
		).toBeVisible()
		await checkLayout(page, 'create')
		await checkLists(page, 'create')

		// Each kind of generated value shows its own controls.
		for (const kind of ['Passphrase', 'API key']) {
			await touchTap(page.getByRole('button', { name: /^Value type/ }))
			await touchTap(page.getByRole('option', { name: kind }))
			await expect(page.getByRole('listbox')).toHaveCount(0)
			await checkLayout(page, `create, ${kind}`)
			await checkLists(page, `create, ${kind}`)
		}

		await touchTap(page.locator('.password-toggle input'))
		await expect(page.getByLabel('Password', { exact: true })).toBeVisible()
		await checkLayout(page, 'create, password open')
		await checkLists(page, 'create, password open')

		await page.goto('/request')
		await checkLayout(page, 'request')
		await touchTap(page.getByRole('button', { name: 'Create request' }))
		await expect(
			page.getByRole('heading', {
				name: 'How long should the request stay open?',
			}),
		).toBeVisible()
		await checkLayout(page, 'request expiry')
		await checkLists(page, 'request expiry')
	})
}

const LONG_FILE =
	'a-very-long-file-name-that-keeps-going-quarterly-report-final-v2.pdf'

// The translations with the longest words, where a key that fits in English
// does not.
for (const lang of ['en', 'es', 'fr', 'de', 'pt']) {
	test(`long content and errors stay inside the page in ${lang}`, async ({
		page,
	}) => {
		test.setTimeout(90_000)
		await page.addInitScript(
			(code) => localStorage.setItem('sealbox.lang', code),
			lang,
		)
		const eachWidth = async (where: string) => {
			for (const width of [320, 414, 660, 768, 1175]) {
				await page.setViewportSize({ width, height: 1800 })
				await checkLayout(page, `${where} at ${width}px`)
			}
		}
		const submit = page.locator('[data-testid="create-submit"] button').first()
		const attach = () =>
			page.locator('input[type="file"]').setInputFiles([
				{
					name: LONG_FILE,
					mimeType: 'application/pdf',
					buffer: Buffer.alloc(4000),
				},
				{ name: 'b.txt', mimeType: 'text/plain', buffer: Buffer.alloc(10) },
			])

		// A failed create: the message belongs in the alert, not in the key.
		await page.route('**/api/secrets', (route) =>
			route.fulfill({ status: 503, json: { status: 503 } }),
		)
		await page.goto('/')
		await attach()
		await expect(page.locator('.file')).toHaveCount(2)
		await eachWidth('files attached')
		await touchTap(submit)
		await expect(page.locator('form [role="alert"]')).toBeVisible()
		await expect(page.locator('.key.retry')).toBeVisible()
		await eachWidth('create failed')
		await page.unroute('**/api/secrets')

		await page.goto('/')
		await attach()
		await touchTap(submit)
		const link = await page.locator('#link').inputValue()
		await eachWidth('created')
		await page.goto(link)
		await touchTap(page.locator('[data-testid="reveal-submit"] button').first())
		await expect(page.locator('.file')).toHaveCount(2)
		await eachWidth('files revealed')

		// The header with the most in it: a long brand name, a long address.
		await page.route('**/branding.json', async (route) => {
			const branding = await (await route.fetch()).json()
			await route.fulfill({
				json: { ...branding, name: 'Example Engineering Company Worldwide' },
			})
		})
		await page.route('**/api/v1/me', (route) =>
			route.fulfill({
				json: {
					authMode: 'oidc',
					authenticated: true,
					email: 'a.rather.long.address@engineering.company.example',
				},
			}),
		)
		await page.goto('/')
		await expect(page.locator('header .brand')).toContainText('Example')
		await expect(page.locator('header .email')).toHaveCount(1)
		await eachWidth('signed in')
	})
}

test('the failed create tray fits a 320px phone in German', async ({
	page,
}) => {
	await page.addInitScript(() => localStorage.setItem('sealbox.lang', 'de'))
	await page.route('**/api/secrets', (route) =>
		route.fulfill({ status: 503, json: { status: 503 } }),
	)
	await page.setViewportSize({ width: 320, height: 1800 })
	await page.goto('/')
	await expect(
		page.getByRole('heading', { name: 'Geheimnis teilen' }),
	).toBeVisible()
	await page.locator('input[type="file"]').setInputFiles([
		{
			name: 'a.txt',
			mimeType: 'text/plain',
			buffer: Buffer.alloc(10),
		},
	])
	await expect(page.locator('.file')).toHaveCount(1)
	await touchTap(page.locator('[data-testid="create-submit"] button').first())
	await expect(page.locator('.key.retry')).toBeVisible()
	await settle(page)
	const fit = await page.evaluate(() => {
		const wrap = document.querySelector('[data-testid="create-submit"]')
		const tray = wrap?.querySelector('.tray')
		const card = wrap?.closest('.card')
		if (!wrap || !tray || !card) return null
		const cardStyle = getComputedStyle(card)
		const padding =
			Number.parseFloat(cardStyle.paddingLeft) +
			Number.parseFloat(cardStyle.paddingRight)
		const box = tray.getBoundingClientRect()
		return {
			trayWidth: box.width,
			cardInner: card.clientWidth - padding,
			scrollWidth: document.scrollingElement?.scrollWidth ?? 0,
			innerWidth: window.innerWidth,
		}
	})
	expect(fit).not.toBeNull()
	expect(
		fit?.scrollWidth,
		'the page has no sideways scroll',
	).toBeLessThanOrEqual(fit?.innerWidth ?? 0)
	expect(
		fit?.trayWidth,
		`the failed tray ${fit?.trayWidth}px fits the card content ${fit?.cardInner}px`,
	).toBeLessThanOrEqual(fit?.cardInner ?? 0)
})

// The full explainer is the longest content the create page can carry: the
// layout checks walk it in every language at every width, from the narrowest
// phone to a wide desktop.
for (const lang of ['en', 'es', 'fr', 'de', 'pt']) {
	test(`the full explainer stays inside the page in ${lang}`, async ({
		page,
	}) => {
		test.setTimeout(90_000)
		await page.addInitScript(
			(code) => localStorage.setItem('sealbox.lang', code),
			lang,
		)
		for (const width of [320, 414, 660, 768, 1175, 1440]) {
			await page.setViewportSize({ width, height: 1800 })
			await page.goto(`${FULL_INTRO_URL}/`)
			await expect(page.locator('.intro details')).toHaveCount(4)
			await expect(page.locator('.intro')).toBeVisible()
			await checkLayout(page, `full intro ${lang} at ${width}px`)
		}
	})
}

// The undo states add a key beside Generate and a notice with its key on the
// recent list: check both in every language at the phone and desktop widths
// named in the task, with nothing overlapping or moving off the card.
const undoRow = (n: number, created: number) => ({
	created_at: new Date(created).toISOString(),
	expires_at: new Date(Date.UTC(2027, 0, 1)).toISOString(),
	views: 1,
	manage_link: `/s/${n.toString(36).padStart(22, '0')}/manage#1.${n.toString(36).padStart(43, 'c')}`,
})

for (const lang of ['en', 'es', 'fr', 'de', 'pt']) {
	test(`undo states stay inside the page in ${lang}`, async ({ page }) => {
		test.setTimeout(120_000)
		await page.addInitScript(
			(code) => localStorage.setItem('sealbox.lang', code),
			lang,
		)
		for (const width of [390, 1280]) {
			await page.setViewportSize({ width, height: 1800 })
			await page.goto('/')
			await expect(page.locator('#secret')).toBeVisible()
			await settle(page)
			const firstRow = page.locator('.gen .row').first()
			const keys = firstRow.locator('button')
			await expect(keys).toHaveCount(2)
			const before = await keys.nth(0).boundingBox()
			await page.locator('#secret').fill('a draft')
			await settle(page)
			const filled = await keys.nth(0).boundingBox()
			expect(Math.abs((filled?.x ?? 0) - (before?.x ?? 0))).toBeLessThan(1)
			expect(Math.abs((filled?.y ?? 0) - (before?.y ?? 0))).toBeLessThan(1)
			await touchTap(keys.nth(1))
			await expect(keys).toHaveCount(3)
			await expect(keys.nth(2)).toBeVisible()
			await settle(page)
			const after = await keys.nth(0).boundingBox()
			expect(Math.abs((after?.x ?? 0) - (filled?.x ?? 0))).toBeLessThan(1)
			expect(Math.abs((after?.y ?? 0) - (filled?.y ?? 0))).toBeLessThan(1)
			await checkLayout(page, `generator undo ${lang} at ${width}px`)
			await checkLists(page, `generator undo ${lang} at ${width}px`)
			await touchTap(keys.nth(2))
			await expect(keys).toHaveCount(2)
			await checkLayout(page, `generator after undo ${lang} at ${width}px`)

			await page.evaluate(
				(rows) => {
					localStorage.setItem('sealbox.recent', JSON.stringify(rows))
				},
				[undoRow(1, Date.UTC(2026, 3, 1)), undoRow(2, Date.UTC(2026, 3, 2))],
			)
			await page.goto('/recent')
			await expect(page.locator('li.row')).toHaveCount(2)
			await touchTap(page.locator('li.row .actions button').first())
			await expect(page.locator('.undo-bar button')).toBeVisible()
			await checkLayout(page, `recent undo bar ${lang} at ${width}px`)
			await touchTap(page.locator('.undo-bar button'))
			await expect(page.locator('li.row')).toHaveCount(2)
			await checkLayout(page, `recent after undo ${lang} at ${width}px`)
			await touchTap(page.locator('.clear button'))
			await expect(page.locator('.undo-bar button')).toBeVisible()
			await checkLayout(page, `recent cleared undo bar ${lang} at ${width}px`)
		}
	})
}
