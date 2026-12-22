import { AxeBuilder } from '@axe-core/playwright'
import { expect, type Page, test } from './fixtures.ts'
import { answerRequest, createRequest, createSecret } from './forms.ts'
import { touchTap } from './touch.ts'

// The behaviour half of the accessibility report: document titles, language sync, focus and
// announcements after transitions, the hidden file input, the invalid-key
// state, unique Remove names, Select names with their value, the theme
// popover state and the bypass blocks. The visual half lives elsewhere.

/** activeId reads document.activeElement's id (or tag when it has none). */
function activeId(page: Page): Promise<string> {
	return page.evaluate(() => {
		const el = document.activeElement
		if (!el) return ''
		return el.id || el.tagName.toLowerCase()
	})
}

/** createAndRemember shares one secret and keeps its manage link in this
 * browser, the way the recent page needs two rows to tell apart. */
async function createAndRemember(page: Page, text: string): Promise<void> {
	await page.goto('/')
	await page.getByLabel('Secret', { exact: true }).fill(text)
	await touchTap(page.getByRole('button', { name: 'Create link' }))
	await expect(
		page.getByRole('heading', { name: 'Your link is ready' }),
	).toBeVisible()
	await touchTap(page.getByText('Remember on this device'))
	await expect(
		page.getByText('Adds the manage link to this browser'),
	).toBeVisible()
}

test('the document title names the route and the state', async ({ page }) => {
	await page.goto('/')
	await expect(page).toHaveTitle(/Share a secret · /)
	await page.goto('/recent')
	await expect(page).toHaveTitle(/Recent links on this device · /)
	await page.goto('/request')
	await expect(page).toHaveTitle(/Request a secret · /)
	await page.goto('/s/0123456789abcdef0123456789ab')
	await expect(page).toHaveTitle(/Someone shared a secret with you · /)
})

test('create renames the document and focuses the ready heading', async ({
	page,
}) => {
	await page.goto('/')
	await page.getByLabel('Secret', { exact: true }).fill('title and focus')
	await touchTap(page.getByRole('button', { name: 'Create link' }))
	await expect(
		page.getByRole('heading', { name: 'Your link is ready' }),
	).toBeVisible()
	// The new card names the document (WCAG 2.4.2) and takes focus, so the
	// transition is announced instead of dropping focus on the body
	// (WCAG 2.4.3).
	await expect(page).toHaveTitle(/Your link is ready · /)
	await expect.poll(() => activeId(page)).toBe('ready-title')
})

test('the request steps focus their new headings', async ({ page }) => {
	await page.goto('/request')
	await touchTap(page.getByRole('button', { name: 'Create request' }))
	await expect(
		page.getByRole('heading', {
			name: 'How long should the request stay open?',
		}),
	).toBeVisible()
	await expect.poll(() => activeId(page)).toBe('req-ttl-title')
	await touchTap(page.getByRole('button', { name: 'Create the links' }))
	await expect(
		page.getByRole('heading', { name: 'Your request links are ready' }),
	).toBeVisible()
	await expect.poll(() => activeId(page)).toBe('req-ready-title')
})

test('an invalid key fails the key, announces the error, keeps focus on the field', async ({
	page,
}) => {
	await page.goto('/s/0123456789abcdef0123456789ab')
	await page.fill('#key', 'not-a-sealbox-key')
	await touchTap(page.locator('[data-testid="key-submit"] button'))
	// The error is announced (WCAG 3.3.1, 4.1.3) ...
	await expect(page.getByRole('alert')).toContainText('does not look like')
	// ... focus stays with the invalid field ...
	await expect.poll(() => activeId(page)).toBe('key')
	// ... and the aurora key shows its failure state, never a green success
	// (WCAG 1.4.1): the failed key says "Failed" and the working retry key
	// says "Try again", not the other way around.
	await expect(
		page.locator('[data-testid="key-submit"] button').first(),
	).toHaveAttribute('aria-label', 'Failed')
	await expect(
		page.locator('[data-testid="key-submit"] button.key.retry'),
	).toHaveAttribute('aria-label', 'Try again')
})

test('a second invalid key is announced again, not silently kept', async ({
	page,
}) => {
	await page.goto('/s/0123456789abcdef0123456789ab')
	const field = page.locator('#key')
	const submit = page.locator('[data-testid="key-submit"] button').first()
	await field.fill('not-a-key')
	await touchTap(submit)
	const alert = page.getByRole('alert')
	await expect(alert).toContainText('does not look like')
	const first = await page.locator('#key-error').elementHandle()
	await field.fill('still-not-a-key')
	await touchTap(submit)
	// The alert node is replaced, so the live region fires a second time.
	await expect
		.poll(async () => first?.evaluate((el) => el.isConnected))
		.toBe(false)
	await expect(alert).toContainText('does not look like')
})

test('the scrollable text boxes are named, focusable groups', async ({
	page,
}) => {
	const { link } = await createSecret(page, 'line\n'.repeat(40))
	await page.goto(link)
	await touchTap(page.getByRole('button', { name: 'Reveal secret' }))
	const plain = page.getByRole('group', { name: 'Secret text' })
	await expect(plain).toHaveAttribute('tabindex', '0')
	await touchTap(page.getByRole('checkbox', { name: 'Code view' }))
	const code = page.getByRole('group', {
		name: 'Secret as code with line numbers',
	})
	await expect(code).toHaveAttribute('tabindex', '0')
	await expect(plain).toHaveCount(0)

	const { publicLink, privateLink } = await createRequest(page)
	await answerRequest(page, publicLink, 'an answer')
	await page.goto(privateLink)
	await touchTap(page.getByRole('button', { name: 'Open the answer' }))
	await expect(
		page.getByRole('group', { name: 'Answer text' }),
	).toHaveAttribute('tabindex', '0')
})

test('required flags and hints are tied to the secret, password and files', async ({
	page,
}) => {
	await page.route('**/api/limits', (route) =>
		route.fulfill({
			json: {
				max_text_bytes: 65536,
				max_file_bytes: 100,
				max_upload_bytes: 1000,
				max_files: 1,
			},
		}),
	)
	await page.goto('/')
	const secret = page.getByLabel('Secret', { exact: true })
	const drop = page.getByRole('button', { name: 'Add files' })
	await expect(drop).toBeVisible()
	// Text is required while no file is attached, and optional once one is.
	await expect(secret).toHaveJSProperty('required', true)
	await page
		.locator('#attach-input')
		.setInputFiles([
			{ name: 'big.txt', mimeType: 'text/plain', buffer: Buffer.alloc(120) },
		])
	await expect(drop).toHaveAttribute('aria-describedby', /attach-refused/)
	const refusedText = await drop.evaluate((el) =>
		(el.getAttribute('aria-describedby') ?? '')
			.split(/\s+/)
			.map((id) => document.getElementById(id)?.textContent ?? '')
			.join(' '),
	)
	expect(refusedText).toContain('too large')
	await page.locator('#attach-input').setInputFiles([
		{ name: 'a.txt', mimeType: 'text/plain', buffer: Buffer.alloc(10) },
		{ name: 'b.txt', mimeType: 'text/plain', buffer: Buffer.alloc(10) },
	])
	await expect(drop).toHaveAttribute('aria-describedby', /attach-violation/)
	await expect(secret).toHaveJSProperty('required', false)

	// Turning the password on makes it required and drops "(optional)".
	await touchTap(page.getByRole('checkbox', { name: 'Password (optional)' }))
	const toggle = page.getByRole('checkbox', {
		name: 'Password (required)',
		exact: true,
	})
	await expect(toggle).toBeVisible()
	await expect(page.locator('.password-toggle')).not.toContainText('optional')
	const pw = page.getByLabel('Password', { exact: true })
	await expect(pw).toHaveJSProperty('required', true)
	await expect(pw).toHaveAttribute('aria-describedby', /password-required/)
	const pwText = await pw.evaluate((el) =>
		(el.getAttribute('aria-describedby') ?? '')
			.split(/\s+/)
			.map((id) => document.getElementById(id)?.textContent ?? '')
			.join(' '),
	)
	expect(pwText).toContain('create the link')
	expect(pwText).toContain('recipient')
	await pw.fill('right horse battery')
	await expect(pw).toHaveAttribute('aria-describedby', 'password-hint')
})

test('the file input is hidden and never a second control', async ({
	page,
}) => {
	await page.goto('/')
	await expect(page.getByRole('button', { name: 'Add files' })).toBeVisible()
	// The picker input is out of the tab order and the accessibility tree
	// (WCAG 2.4.7, 4.1.2): no label points at it, and it is hidden.
	await expect(page.locator('label[for="attach-input"]')).toHaveCount(0)
	await expect(page.locator('#attach-input')).toBeHidden()
	// Tabbing past the drop zone never lands on the input.
	await page.getByRole('button', { name: 'Add files' }).focus()
	await page.keyboard.press('Tab')
	await expect.poll(() => activeId(page)).not.toBe('attach-input')
})

test('adding and removing files announces the count and keeps focus in the list', async ({
	page,
}) => {
	await page.goto('/')
	await expect(page.getByRole('button', { name: 'Add files' })).toBeVisible()
	await page.locator('#attach-input').setInputFiles([
		{ name: 'one.txt', mimeType: 'text/plain', buffer: Buffer.from('one') },
		{ name: 'two.txt', mimeType: 'text/plain', buffer: Buffer.from('two') },
	])
	const status = page.locator('.attach [role="status"]')
	await expect(status).toHaveText('2 files attached.')
	const first = page.getByRole('button', { name: 'Remove one.txt' })
	await first.focus()
	await page.keyboard.press('Enter')
	await expect(page.locator('.file')).toHaveCount(1)
	// The next Remove key takes focus instead of dropping it on the body.
	const second = page.getByRole('button', { name: 'Remove two.txt' })
	await expect(second).toBeFocused()
	await expect(status).toHaveText('1 file attached.')
	await page.keyboard.press('Enter')
	await expect(page.locator('.file')).toHaveCount(0)
	// With no row left, focus returns to the drop zone.
	await expect(page.getByRole('button', { name: 'Add files' })).toBeFocused()
	await expect(status).toHaveText('No files attached.')
})

test('every Remove button on the recent list names its row', async ({
	page,
}) => {
	await createAndRemember(page, 'first secret for the a11y list')
	await createAndRemember(page, 'second secret for the a11y list')
	await page.goto('/recent')
	// Each button keeps the visible word "Remove" and carries the row's
	// creation date in its accessible name (WCAG 4.1.2, 2.5.3).
	const removes = page.getByRole('button', {
		name: /Remove link [12], created/,
	})
	await expect(removes).toHaveCount(2)
	const labels = await removes.evaluateAll((els) =>
		els.map((el) => el.getAttribute('aria-label') ?? ''),
	)
	// Rows made in the same minute carry their row number too (WCAG 2.4.6).
	expect(labels.some((label) => /^Remove link 1, created /.test(label))).toBe(
		true,
	)
	expect(labels.some((label) => /^Remove link 2, created /.test(label))).toBe(
		true,
	)
	const manages = page.getByRole('link', {
		name: /Manage link [12], created/,
	})
	await expect(manages).toHaveCount(2)
	await expect(removes.first()).toContainText('Remove')
})

test('deleting on the manage page announces the new state and focuses the heading', async ({
	page,
}) => {
	const { manage } = await createSecret(page, 'delete focus')
	await page.goto(manage)
	await expect(
		page.getByRole('heading', { name: 'Secret status' }),
	).toBeVisible()
	await touchTap(page.getByRole('button', { name: 'Delete secret now' }))
	const hold = page.getByRole('button', {
		name: /Hold to delete permanently/,
	})
	await expect(hold).toBeFocused()
	await page.keyboard.down('Space')
	await page.waitForTimeout(1900)
	await page.keyboard.up('Space')
	await expect(page.locator('.badge[data-state="burned"]')).toHaveText(
		'Deleted',
	)
	await expect(
		page.getByRole('heading', { name: 'Secret status' }),
	).toBeFocused()
	await expect(page.locator('.badge[role="status"]')).toHaveText('Deleted')
})

test('forced colours keep the theme swatches and trigger dot visible', async ({
	page,
	browserName,
}) => {
	test.skip(
		browserName === 'webkit',
		'WebKit has no forced colours mode and no forced-color-adjust',
	)
	await page.emulateMedia({ forcedColors: 'active' })
	await page.goto('/')
	const dot = page.locator('[data-testid="theme-picker"] .dot')
	await expect(dot).toHaveCSS('forced-color-adjust', 'none')
	expect(
		await dot.evaluate((el) => getComputedStyle(el).backgroundColor),
	).not.toBe('rgba(0, 0, 0, 0)')
	await page.getByTestId('theme-picker').click()
	const swatches = page.locator('.swatch')
	await expect(swatches).toHaveCount(8)
	for (const swatch of await swatches.all()) {
		await expect(swatch).toHaveCSS('forced-color-adjust', 'none')
		expect(
			await swatch.evaluate((el) => getComputedStyle(el).backgroundColor),
		).not.toBe('rgba(0, 0, 0, 0)')
	}
})

test('the theme panel closes when focus leaves it', async ({ page }) => {
	await page.setViewportSize({ width: 320, height: 640 })
	await page.goto('/')
	await expect(
		page.getByRole('heading', { name: 'Share a secret' }),
	).toBeVisible()
	const trigger = page.getByTestId('theme-picker')
	const panel = page.getByTestId('theme-panel')
	await trigger.focus()
	await page.keyboard.press('Enter')
	await expect(panel).toBeVisible()
	await expect(page.getByTestId('theme-preset-blue')).toBeAttached()
	let left = false
	for (let i = 0; i < 30 && !left; i++) {
		await page.keyboard.press('Tab')
		left = await page.evaluate(
			() => !document.activeElement?.closest('[data-testid="theme-panel"]'),
		)
	}
	expect(left, 'Tab walks out of the panel').toBe(true)
	// Leaving closes it, so it cannot hide the controls below (WCAG 2.4.11).
	await expect(panel).toBeHidden()
	await expect(trigger).toHaveAttribute('aria-expanded', 'false')
})

test('recent rows stay above the undo bar while tabbing', async ({ page }) => {
	test.setTimeout(60_000)
	const rows = Array.from({ length: 12 }, (_, n) => ({
		created_at: new Date(Date.UTC(2026, 3, 1) + n * 60_000).toISOString(),
		expires_at: new Date(Date.UTC(2027, 0, 1)).toISOString(),
		views: 1,
		manage_link: `/s/${(n + 1).toString(36).padStart(22, '0')}/manage#1.${(n + 1).toString(36).padStart(43, 'c')}`,
	}))
	for (const viewport of [
		{ width: 1280, height: 600 },
		{ width: 390, height: 844 },
	]) {
		await page.setViewportSize(viewport)
		await page.goto('/')
		await page.evaluate(
			(entries) =>
				localStorage.setItem('sealbox.recent', JSON.stringify(entries)),
			rows,
		)
		await page.goto('/recent')
		await expect(page.locator('li.row')).toHaveCount(12)
		await page.getByRole('button', { name: /^Remove link 1, created/ }).focus()
		await page.keyboard.press('Enter')
		await expect(page.locator('.undo-bar')).toBeVisible()
		await expect(page.locator('li.row')).toHaveCount(11)
		let checked = 0
		for (let i = 0; i < 30; i++) {
			await page.keyboard.press('Tab')
			const inList = await page.evaluate(
				() => document.activeElement?.closest('.list') != null,
			)
			if (!inList) break
			checked++
			// WebKit moves the focus first and scrolls a frame later, so the
			// position that counts is the one the page settles on.
			await expect
				.poll(
					() =>
						page.evaluate(() => {
							const row = document.activeElement?.getBoundingClientRect()
							const bar = document
								.querySelector('.undo-bar')
								?.getBoundingClientRect()
							if (!row || !bar) return 'no focused row or undo bar'
							if (row.top < 0) return `starts at ${row.top}, off screen`
							if (row.bottom > bar.top + 1)
								return `ends at ${row.bottom}, under the bar at ${bar.top}`
							return 'clear'
						}),
					{
						message: `${viewport.width}x${viewport.height}: focused row ${checked} clears the undo bar`,
					},
				)
				.toBe('clear')
		}
		expect(checked).toBeGreaterThan(4)
	}
})

test('the theme trigger exposes its state and hands focus over', async ({
	page,
}) => {
	await page.goto('/')
	const trigger = page.getByTestId('theme-picker')
	await expect(trigger).toHaveAttribute('aria-expanded', 'false')
	await trigger.focus()
	await page.keyboard.press('Enter')
	await expect(trigger).toHaveAttribute('aria-expanded', 'true')
	await expect(page.getByTestId('theme-panel')).toBeVisible()
	// Focus moves into the panel on open (WCAG 2.4.3) ...
	await expect
		.poll(() =>
			page.evaluate(() =>
				Boolean(document.activeElement?.closest('[data-testid="theme-panel"]')),
			),
		)
		.toBe(true)
	await page.keyboard.press('Escape')
	await expect(trigger).toHaveAttribute('aria-expanded', 'false')
	// ... and back to the trigger on close.
	await expect
		.poll(() =>
			page.evaluate(() => {
				const el = document.activeElement as HTMLElement | null
				return el?.dataset.testid ?? ''
			}),
		)
		.toBe('theme-picker')
})

test('the skip link is the first stop and reaches main', async ({ page }) => {
	await page.goto('/')
	// The page is a client-rendered SPA: wait for the app before tabbing, or
	// the first Tab lands on the empty document and focus never moves.
	await expect(
		page.getByRole('heading', { name: 'Share a secret' }),
	).toBeVisible()
	await page.keyboard.press('Tab')
	await expect
		.poll(() =>
			page.evaluate(() => document.activeElement?.textContent?.trim() ?? ''),
		)
		.toBe('Skip to main content')
	await page.keyboard.press('Enter')
	await expect.poll(() => activeId(page)).toBe('main')
})

test('the header controls are a named navigation landmark', async ({
	page,
}) => {
	await page.goto('/')
	await expect(page.getByRole('navigation', { name: 'Site' })).toBeVisible()
})

test('the create shortcut is exposed to assistive technology', async ({
	page,
}) => {
	test.skip(
		test.info().project.name !== 'chromium',
		'the hint is hidden on touch devices, where the shortcut does not exist',
	)
	await page.goto('/')
	const hint = page.locator('.shortcut')
	await expect(hint).toContainText('or press')
	await expect(hint).not.toHaveAttribute('aria-hidden', 'true')
	// The hint is real text at the caption size (14 px floor), not a
	// decorative fragment (WCAG 1.4.3 is measured in the visual spec).
	const size = await hint.evaluate((el) =>
		Number.parseFloat(getComputedStyle(el).fontSize),
	)
	expect(size).toBeGreaterThanOrEqual(14)
	// The submit key names the hint as its description, so focusing the key
	// announces the shortcut (WCAG 3.3.1, 4.1.2).
	const key = page.locator('[data-testid="create-submit"] button')
	await expect(key).toHaveAttribute('aria-describedby', 'create-shortcut')
	await expect(hint).toHaveAttribute('id', 'create-shortcut')
})

test('the respond shortcut is exposed to assistive technology', async ({
	page,
}) => {
	test.skip(
		test.info().project.name !== 'chromium',
		'the hint is hidden on touch devices, where the shortcut does not exist',
	)
	// Reach the respond page through the request flow: create a request and
	// open its public link, the way a recipient would.
	await page.goto('/request')
	await touchTap(page.getByRole('button', { name: 'Create request' }))
	await touchTap(page.getByRole('button', { name: 'Create the links' }))
	await expect(
		page.getByRole('heading', { name: 'Your request links are ready' }),
	).toBeVisible()
	const publicLink = await page.locator('#req-public').inputValue()
	await page.goto(publicLink)
	await expect(
		page.getByRole('heading', { name: 'Someone asked you for a secret' }),
	).toBeVisible()
	const hint = page.locator('.shortcut')
	await expect(hint).toContainText('or press')
	await expect(hint).not.toHaveAttribute('aria-hidden', 'true')
	const key = page.locator('[data-testid="send-submit"] button')
	await expect(key).toHaveAttribute('aria-describedby', 'respond-shortcut')
	await expect(hint).toHaveAttribute('id', 'respond-shortcut')
})

test('on a phone the value type prefix moves above the control and the value fits', async ({
	page,
}) => {
	test.setTimeout(60_000)
	test.skip(
		test.info().project.name !== 'chromium',
		'one viewport check covers every language',
	)
	await page.setViewportSize({ width: 320, height: 800 })
	await page.goto('/')
	await expect(page.getByRole('button', { name: /^Value type/ })).toBeVisible()
	for (const lang of ['en', 'es', 'fr', 'de', 'pt']) {
		await page.locator('.lang-select').selectOption(lang)
		const prefix = page.locator('.gen .kind-prefix')
		await expect(prefix).toBeVisible()
		const trigger = page.locator('.gen .kind-pick button')
		// The control resizes to the new language's value: wait for it to fit.
		await expect
			.poll(() =>
				page
					.locator('.gen .kind-pick .val')
					.evaluate((el) => el.scrollWidth > el.clientWidth + 1),
			)
			.toBe(false)
		const boxes = {
			prefix: await prefix.boundingBox(),
			trigger: await trigger.boundingBox(),
			val: await page.locator('.gen .kind-pick .val').boundingBox(),
		}
		expect(boxes.prefix?.y ?? 0).toBeLessThan(boxes.trigger?.y ?? 0)
		expect(boxes.val?.x ?? 0).toBeGreaterThanOrEqual(0)
		expect(
			(boxes.val?.x ?? 0) + (boxes.val?.width ?? 0),
			`${lang}: value stays in the viewport`,
		).toBeLessThanOrEqual(320)
		const overflow = await page.evaluate(
			() => (document.scrollingElement?.scrollWidth ?? 0) - window.innerWidth,
		)
		expect(overflow, `${lang}: no sideways scroll`).toBeLessThanOrEqual(0)
	}
})

test('the selects name themselves with their visible value', async ({
	page,
}) => {
	await page.goto('/')
	// WCAG 2.5.3 label in name: the accessible name carries the visible
	// label and the visible value.
	await expect(
		page.getByRole('button', { name: 'Expires after: 1 day' }),
	).toBeVisible()
	await expect(
		page.getByRole('button', { name: 'Value type: Random password' }),
	).toBeVisible()
})

test('the language menu names each language in its own lang', async ({
	page,
}) => {
	await page.goto('/')
	await expect(page.locator('.lang-select')).toBeVisible()
	const options = await page
		.locator('.lang-select option')
		.evaluateAll((els) => els.map((el) => [el.value, el.getAttribute('lang')]))
	expect(options).toEqual([
		['en', 'en'],
		['es', 'es'],
		['fr', 'fr'],
		['de', 'de'],
		['pt', 'pt'],
	])
})

test('the document language follows the UI language from the first render', async ({
	browser,
}) => {
	// A browser whose locale the UI serves: the document language must be
	// Spanish from the first render, not only after touching the language
	// select (WCAG 3.1.1).
	const context = await browser.newContext({ locale: 'es-ES' })
	const page = await context.newPage()
	await page.goto('/')
	await expect(
		page.getByRole('heading', { name: 'Comparte un secreto' }),
	).toBeVisible()
	await expect
		.poll(() => page.evaluate(() => document.documentElement.lang))
		.toBe('es')
	await context.close()
})

test('a browser that prefers a language we lack gets its next one', async ({
	browser,
}) => {
	const context = await browser.newContext()
	await context.addInitScript(() => {
		Object.defineProperty(navigator, 'languages', {
			get: () => ['ca-ES', 'es-ES', 'en'],
		})
	})
	const page = await context.newPage()
	await page.goto('/')
	await expect(
		page.getByRole('heading', { name: 'Comparte un secreto' }),
	).toBeVisible()
	await expect(page.locator('html')).toHaveAttribute('lang', 'es')
	await context.close()
})

test('axe finds no violations on the undo states', async ({ page }) => {
	const violations = async (scan: Page) =>
		(
			await new AxeBuilder({ page: scan })
				.disableRules('color-contrast')
				.analyze()
		).violations

	await page.goto('/')
	const field = page.getByLabel('Secret', { exact: true })
	await field.waitFor({ state: 'visible' })
	await field.fill('a draft')
	const keys = page.locator('.gen .row').first().locator('button')
	await touchTap(keys.nth(1))
	await expect(keys.nth(2)).toBeVisible()
	// Let the key finish morphing its saved label before axe compares the
	// visible letters with the accessible name.
	await expect(keys.nth(1).locator('.out')).toHaveCount(0)
	expect(await violations(page)).toEqual([])

	await page.evaluate(() => {
		const id = (n: number) => n.toString(36).padStart(22, '0')
		const token = (n: number) => n.toString(36).padStart(43, 'c')
		localStorage.setItem(
			'sealbox.recent',
			JSON.stringify([
				{
					created_at: new Date(Date.UTC(2026, 3, 1)).toISOString(),
					expires_at: new Date(Date.UTC(2027, 0, 1)).toISOString(),
					views: 1,
					manage_link: `/s/${id(1)}/manage#1.${token(1)}`,
				},
			]),
		)
	})
	await page.goto('/recent')
	await expect(page.locator('li.row')).toHaveCount(1)
	await touchTap(page.locator('li.row .actions button').first())
	await expect(page.locator('.undo-bar button')).toBeVisible()
	expect(await violations(page)).toEqual([])
})

test('axe finds no violations on the main pages', async ({ page }) => {
	// The automated sweep: the violations axe can see on the routes and
	// states this work touched. Colour contrast is measured and owned by the
	// visual half of the report (the branded instance palette moves the faint
	// tokens), and the aurora library internals are owned by the library.
	const violations = async (scan: Page) =>
		(
			await new AxeBuilder({ page: scan })
				.disableRules('color-contrast')
				.analyze()
		).violations

	await page.goto('/')
	await expect(
		page.getByRole('heading', { name: 'Share a secret' }),
	).toBeVisible()
	expect(await violations(page)).toEqual([])

	await page.goto('/recent')
	await expect(
		page.getByRole('heading', { name: /Recent links/ }),
	).toBeVisible()
	expect(await violations(page)).toEqual([])

	await page.goto('/request')
	await expect(
		page.getByRole('heading', { name: 'Request a secret' }),
	).toBeVisible()
	expect(await violations(page)).toEqual([])

	await page.goto('/s/0123456789abcdef0123456789ab')
	await expect(
		page.getByRole('heading', { name: /Someone shared/ }),
	).toBeVisible()
	expect(await violations(page)).toEqual([])
})
