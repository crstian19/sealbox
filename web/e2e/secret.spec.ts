import {
	allowClipboard,
	expect,
	type Locator,
	type Page,
	test,
} from './fixtures.ts'
import { chooseViews, createSecret } from './forms.ts'
import {
	clearSelection,
	doubleClickText,
	dragText,
	selectedText,
} from './selection.ts'
import { touchTap } from './touch.ts'

test.beforeEach(async ({ context, browserName }) => {
	await allowClipboard(context, browserName)
})

async function create(
	page: Page,
	text: string,
	opts: { views?: string; password?: string } = {},
) {
	await page.goto('/')
	await page.getByLabel('Secret', { exact: true }).fill(text)
	if (opts.views) await chooseViews(page, opts.views)
	if (opts.password) {
		// The form has a password kind in its value generator as well, so the
		// switch is reached by its own name instead of the first text match.
		await touchTap(page.getByRole('checkbox', { name: 'Password (optional)' }))
		// The password field is an aurora PasswordField: a closed key that
		// unfolds into the input on focus. The fill focuses it first.
		await page.getByLabel('Password', { exact: true }).fill(opts.password)
	}
	await touchTap(page.getByRole('button', { name: 'Create link' }))
	await expect(
		page.getByRole('heading', { name: 'Your link is ready' }),
	).toBeVisible()
	const link = await page.locator('#link').inputValue()
	const linkNoKey = await page.locator('#link-no-key').inputValue()
	const key = await page.locator('#key-only').inputValue()
	const manage = await page.locator('#manage').inputValue()
	return { link, linkNoKey, key, manage }
}

test('create, reveal once, then gone', async ({ page }) => {
	const secret = 'db-prod admin: Hk7!vR2#pLq9\n<script>alert(1)</script>'
	const { link } = await create(page, secret)
	expect(link).toMatch(/\/s\/[A-Za-z0-9_-]{22}#1\.[A-Za-z0-9_-]{43}$/)

	await page.goto(link)
	// The key leaves the address bar as soon as the page reads it.
	await expect(page).not.toHaveURL(/#/)
	await touchTap(page.getByRole('button', { name: 'Reveal secret' }))
	await expect(page.locator('.secret-box .real')).toHaveText(secret)
	await expect(page.getByText('This was the last view')).toBeVisible()

	await page.goto(link)
	await expect(
		page.getByRole('heading', { name: 'This secret is not available' }),
	).toBeVisible()
})

test('the reveal wave leaves the real text alone', async ({ page }) => {
	// 'q' is not one of the glyphs, so a character of the wave can never pass
	// for a character of the secret.
	const secret = 'qqqq qqqq\nqqqq\tqqqq qqqq'
	const { link } = await create(page, secret)

	await page.goto(link)
	await touchTap(page.getByRole('button', { name: 'Reveal secret' }))

	// Caught on the first frame the layer is drawn: the real text is what the
	// page holds from that moment, in one text node, so what a copy, a download
	// or a reader gets never depends on the wave. The layer is one glyph per
	// character of the text, with its whitespace where it was.
	const first = await page.evaluate(
		() =>
			new Promise<{
				text: string
				nodes: number
				hidden: string | null
				glyphs: string[]
				/** Where the layer sits in the element: inset 0 means (0, 0). */
				layerAt: { x: number; y: number }
			} | null>((resolve) => {
				const offset = (inner: Element, outer: Element) => {
					const a = inner.getBoundingClientRect()
					const b = outer.getBoundingClientRect()
					return { x: a.x - b.x, y: a.y - b.y }
				}
				const deadline = performance.now() + 5000
				const look = () => {
					const element = document.querySelector('.secret-box pre')
					const real = element?.querySelector('.real')
					const layer = element?.querySelector('.layer')
					if (element && real && layer) {
						resolve({
							text: real.textContent ?? '',
							nodes: real.childNodes.length,
							hidden: layer.getAttribute('aria-hidden'),
							glyphs: Array.from(layer.textContent ?? ''),
							layerAt: offset(layer, element),
						})
						return
					}
					if (performance.now() > deadline) resolve(null)
					else requestAnimationFrame(look)
				}
				look()
			}),
	)
	expect(first).not.toBeNull()
	const glyphs = first?.glyphs ?? []
	expect(first?.text).toBe(secret)
	expect(first?.nodes).toBe(1)
	expect(first?.hidden).toBe('true')
	expect(glyphs).toHaveLength(Array.from(secret).length)
	for (const [at, character] of Array.from(secret).entries()) {
		if (!/\s/.test(character)) continue
		expect(glyphs[at]).toBe(character)
	}
	// Caught this early, most of the characters are still cycling: they are
	// glyphs, not the real ones.
	expect(glyphs.filter((character) => character === 'q').length).toBeLessThan(
		Array.from(secret).filter((character) => character === 'q').length,
	)

	// A screen reader gets the real text once: the layer is not in the tree.
	const spoken = secret.replace(/\s+/g, ' ')
	const snapshot = await page.locator('.secret-box').ariaSnapshot()
	expect(snapshot).toBe(`- group "Secret text": ${spoken}`)

	// The layer is drawn on the element's own box (inset 0), not in the flow:
	// it takes no space, so the text keeps the place it already had.
	expect(first?.layerAt.x).toBeCloseTo(0, 0)
	expect(first?.layerAt.y).toBeCloseTo(0, 0)

	// Selecting the text by hand takes the real one too: the layer is
	// pointer-events: none and user-select: none, so a drag crosses it without
	// picking a glyph up.
	const shown = page.locator('.secret-box .real')
	expect(
		await page.evaluate(() => {
			const el = document.querySelector('.secret-box .real')
			const selection = window.getSelection()
			if (!el || !selection) return 'nothing selected'
			const range = document.createRange()
			range.selectNodeContents(el)
			selection.removeAllRanges()
			selection.addRange(range)
			return selection.toString()
		}),
	).toBe(secret)

	// A copy during the wave takes the real text, not what the layer shows.
	// Keep what the page hands to writeText: reading the clipboard back needs
	// a Chromium-only permission, while the copy outcome and this argument
	// prove the same thing in every engine.
	await page.evaluate(() => {
		const clipboard = navigator.clipboard
		const original = clipboard.writeText.bind(clipboard)
		let copied = ''
		Object.defineProperty(window, '__copiedText', {
			configurable: true,
			get: () => copied,
		})
		clipboard.writeText = async (value: string) => {
			copied = value
			await original(value)
		}
	})
	await touchTap(page.getByRole('button', { name: /^Copy secret/ }))
	await expect(page.getByRole('button', { name: /^Copied/ })).toBeVisible()
	expect(
		await page.evaluate(
			() => (window as unknown as { __copiedText: string }).__copiedText,
		),
	).toBe(secret)

	// The wave ends and leaves nothing behind: the same text, in the same box,
	// in one text node, with no layer.
	await expect(page.locator('.secret-box .layer')).toHaveCount(0)
	await expect(shown).toHaveText(secret)
	expect(
		await page.evaluate(
			() => document.querySelector('.secret-box .real')?.childNodes.length,
		),
	).toBe(1)
})

test('part of the revealed secret can be selected, not only all of it', async ({
	page,
}) => {
	const secret = 'db-prod admin: Hk7!vR2#pLq9'
	const { link } = await create(page, secret)

	await page.goto(link)
	await touchTap(page.getByRole('button', { name: 'Reveal secret' }))
	const real = page.locator('.secret-box .real')
	await expect(real).toHaveText(secret)
	// The wave is over: what is selected from here is the text in the box.
	await expect(page.locator('.secret-box .layer')).toHaveCount(0)

	// A double click takes the word under the pointer, not the whole box.
	await doubleClickText(page, '.secret-box .real', secret.indexOf('admin'), 5)
	expect(await selectedText(page)).toBe('admin')

	// A drag takes exactly the characters it covers, and copying it gives
	// back those characters and nothing else.
	await clearSelection(page)
	await dragText(page, '.secret-box .real', secret.indexOf('Hk7'), 7)
	expect(await selectedText(page)).toBe('Hk7!vR2')

	// The same is true of the code view, which draws the secret in the same
	// kind of box.
	await touchTap(page.getByRole('checkbox', { name: 'Code view' }))
	await expect(page.locator('.code-box .real')).toHaveText(secret)
	await expect(page.locator('.code-box .layer')).toHaveCount(0)
	await clearSelection(page)
	await dragText(page, '.code-box .real', secret.indexOf('Hk7'), 7)
	expect(await selectedText(page)).toBe('Hk7!vR2')
})

test('a long secret reveals whole with only its start animated', async ({
	page,
}) => {
	// Well past the animated part: the rest is shown at once, and the plain
	// text of the box is complete from the start.
	const secret = 'q'.repeat(5000)
	const { link } = await create(page, secret)

	await page.goto(link)
	await touchTap(page.getByRole('button', { name: 'Reveal secret' }))
	await expect(page.locator('.secret-box .real')).toHaveText(secret)
	// The wave covers the same box whatever the length, then goes away.
	await expect(page.locator('.secret-box .layer')).toHaveCount(0)
	await expect(page.locator('.secret-box .real')).toHaveText(secret)
})

test('a link preview does not burn: loading the page spends no view', async ({
	page,
}) => {
	const { link } = await create(page, 'preview-safe')
	await page.goto(link)
	await expect(
		page.getByRole('button', { name: 'Reveal secret' }),
	).toBeVisible()
	await page.goto(link)
	await touchTap(page.getByRole('button', { name: 'Reveal secret' }))
	await expect(page.locator('.secret-box .real')).toHaveText('preview-safe')
})

test('password: a wrong guess does not burn, the right one reveals', async ({
	page,
}) => {
	const { link } = await create(page, 'behind a password', {
		password: 'correct horse',
	})
	await page.goto(link)
	await page.getByLabel('Password').fill('wrong')
	await touchTap(page.getByRole('button', { name: 'Reveal secret' }))
	await expect(page.getByText('That password did not work')).toBeVisible()
	// The right password goes through the retry key beside the failed one.
	await page.getByLabel('Password').fill('correct horse')
	await touchTap(page.getByRole('button', { name: 'Try again' }))
	await expect(page.locator('.secret-box .real')).toHaveText(
		'behind a password',
	)
})

test('split delivery: link without key asks for the key', async ({ page }) => {
	const { linkNoKey, key } = await create(page, 'two channels')
	await page.goto(linkNoKey)
	await page.getByLabel('Key').fill('not a key')
	await touchTap(page.getByRole('button', { name: 'Continue' }))
	await expect(page.getByText('does not look like a sealbox key')).toBeVisible()
	await page.getByLabel('Key').fill(key)
	await touchTap(page.getByRole('button', { name: 'Try again' }))
	await touchTap(page.getByRole('button', { name: 'Reveal secret' }))
	await expect(page.locator('.secret-box .real')).toHaveText('two channels')
})

test('leaving the page mid-wave cancels the wave', async ({ page }) => {
	const { link } = await create(page, 'wave-interrupted')
	await page.goto(link)
	await touchTap(page.getByRole('button', { name: 'Reveal secret' }))
	await expect(page.locator('.secret-box .layer')).toHaveCount(1)

	// The wave belongs to the page it was drawn on: leaving takes it with it.
	await page.goto('/')
	await expect(
		page.getByRole('heading', { name: 'Share a secret' }),
	).toBeVisible()
	expect(
		await page.evaluate(() => document.querySelectorAll('.layer').length),
	).toBe(0)
})

test('created page deletes the secret with a mouse hold', async ({ page }) => {
	const { link } = await create(page, 'delete-from-created-mouse')

	await touchTap(page.getByRole('button', { name: 'Delete secret now' }))
	const hold = page.getByRole('button', {
		name: /Hold to delete permanently/,
	})
	const box = await settledBox(hold)
	await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2)
	await page.mouse.down()
	await page.waitForTimeout(2200)
	await page.mouse.up()

	await expect(
		page.getByRole('heading', { name: 'The secret has been deleted.' }),
	).toBeVisible()
	await page.goto(link)
	await expect(
		page.getByRole('heading', { name: 'This secret is not available' }),
	).toBeVisible()
})

test('created page deletes the secret with the keyboard', async ({ page }) => {
	const { link } = await create(page, 'delete-from-created-keyboard')

	await tabTo(page, page.getByRole('button', { name: 'Delete secret now' }))
	await page.keyboard.press('Enter')
	const hold = page.getByRole('button', {
		name: /Hold to delete permanently/,
	})
	await expect(hold).toBeFocused()
	await page.keyboard.down('Space')
	await page.waitForTimeout(2200)
	await page.keyboard.up('Space')

	const deleted = page.getByRole('heading', {
		name: 'The secret has been deleted.',
	})
	await expect(deleted).toBeVisible()
	await expect(deleted).toBeFocused()
	await page.goto(link)
	await expect(
		page.getByRole('heading', { name: 'This secret is not available' }),
	).toBeVisible()
})

test('manage link shows the status and deletes the secret', async ({
	page,
}) => {
	const { link, manage } = await create(page, 'managed', { views: '2 times' })
	await page.goto(manage)
	await expect(page.getByText('Not opened yet')).toBeVisible()

	await page.goto(link)
	await touchTap(page.getByRole('button', { name: 'Reveal secret' }))
	await expect(page.locator('.secret-box .real')).toHaveText('managed')

	await page.goto(manage)
	await expect(page.getByText('1 / 2')).toBeVisible()
	await touchTap(page.getByRole('button', { name: 'Delete secret now' }))
	// The sheet refuses a single click: hold the key until the bar fills.
	// The sheet slides in on a spring, so wait until the key stops moving
	// before pressing, or the press lands where the key used to be.
	{
		const hold = page.getByRole('button', {
			name: 'Hold to delete permanently',
		})
		const box = await settledBox(hold)
		await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2)
		await page.mouse.down()
		await page.waitForTimeout(2200)
		await page.mouse.up()
	}
	// The page reloads the status after the burn: the badge says so.
	await expect(page.locator('.badge[data-state="burned"]')).toBeVisible()

	await page.goto(link)
	await expect(
		page.getByRole('heading', { name: 'This secret is not available' }),
	).toBeVisible()
})

test('the manage badge counts the views left after the first one', async ({
	page,
}) => {
	const { link, manage } = await create(page, 'countdown', {
		views: '2 times',
	})
	await page.goto(link)
	await touchTap(page.getByRole('button', { name: 'Reveal secret' }))
	await expect(page.locator('.secret-box .real')).toHaveText('countdown')

	// The state stays 'ready', but the secret has been opened once and one
	// view is left: the badge must not claim it was never opened.
	await page.goto(manage)
	await expect(page.locator('.badge[data-state="ready"]')).toHaveText(
		'Opened · 1 view left',
	)
})

test('manage page deletes the secret with the keyboard', async ({ page }) => {
	const { link, manage } = await create(page, 'keyboard-burn')
	await page.goto(manage)
	await expect(page.getByText('Not opened yet')).toBeVisible()

	// Keyboard only: Tab reaches the delete trigger, Enter opens the sheet.
	await tabTo(page, page.getByRole('button', { name: 'Delete secret now' }))
	await page.keyboard.press('Enter')

	// Opening the sheet moves the focus to the hold key.
	const hold = page.getByRole('button', {
		name: /Hold to delete permanently/,
	})
	await expect(hold).toBeFocused()

	// Space holds the key; releasing past the hold time burns the secret.
	await page.keyboard.down('Space')
	await page.waitForTimeout(2200)
	await page.keyboard.up('Space')

	// The page reloads the status after the burn: the badge says so.
	await expect(page.locator('.badge[data-state="burned"]')).toBeVisible()

	await page.goto(link)
	await expect(
		page.getByRole('heading', { name: 'This secret is not available' }),
	).toBeVisible()
})

test('manage page keeps the secret when Space is released early', async ({
	page,
}) => {
	const { link, manage } = await create(page, 'early-release')
	await page.goto(manage)
	await expect(page.getByText('Not opened yet')).toBeVisible()

	await tabTo(page, page.getByRole('button', { name: 'Delete secret now' }))
	await page.keyboard.press('Enter')
	const hold = page.getByRole('button', {
		name: /Hold to delete permanently/,
	})
	await expect(hold).toBeFocused()

	// A short press drains the fill and confirms nothing; Escape closes.
	await page.keyboard.down('Space')
	await page.waitForTimeout(300)
	await page.keyboard.up('Space')
	await page.keyboard.press('Escape')
	await expect(page.getByRole('dialog')).toBeHidden()

	// The secret survived: the link still reveals it.
	await page.goto(link)
	await touchTap(page.getByRole('button', { name: 'Reveal secret' }))
	await expect(page.locator('.secret-box .real')).toHaveText('early-release')
})

test('reduced motion still completes the reveal and delete flows', async ({
	page,
}) => {
	// The springs and morphs step aside; the flows must still run end to end.
	await page.emulateMedia({ reducedMotion: 'reduce' })
	const { link, manage } = await create(page, 'reduced-motion', {
		views: '2 times',
	})

	await page.goto(link)
	await touchTap(page.getByRole('button', { name: 'Reveal secret' }))
	await expect(page.locator('.secret-box .real')).toHaveText('reduced-motion')
	// The reader asked for less motion: the text at once, and no layer drawn
	// over it at any point.
	await expect(page.locator('.secret-box .layer')).toHaveCount(0)

	await page.goto(manage)
	await expect(page.getByText('1 / 2')).toBeVisible()
	await tabTo(page, page.getByRole('button', { name: 'Delete secret now' }))
	await page.keyboard.press('Enter')
	const hold = page.getByRole('button', {
		name: /Hold to delete permanently/,
	})
	await expect(hold).toBeFocused()
	await page.keyboard.down('Space')
	await page.waitForTimeout(2200)
	await page.keyboard.up('Space')
	await expect(page.locator('.badge[data-state="burned"]')).toBeVisible()
})

test.describe('interface languages', () => {
	// expiries holds the option labels duration() must produce: 1 hour,
	// 4 hours, 1 day, 3 days, 1 week. views holds the plural forms for
	// 1, 2, 3, 5 and 10 openings. The two controls are aurora widgets, so
	// the labels are read from their open list, not from a native select.
	const languages = [
		{
			code: 'es',
			heading: 'Comparte un secreto',
			expires: 'Caduca en',
			viewsLabel: 'Se puede abrir',
			passwordLabel: 'Contraseña',
			passwordShow: 'Mostrar contraseña',
			passwordHide: 'Ocultar contraseña',
			expiries: ['1 hora', '4 horas', '1 día', '3 días', '1 semana'],
			views: ['1 vez', '2 veces', '3 veces', '5 veces', '10 veces'],
		},
		{
			code: 'fr',
			heading: 'Partagez un secret',
			expires: 'Expire après',
			viewsLabel: 'Peut être ouvert',
			passwordLabel: 'Mot de passe',
			passwordShow: 'Afficher le mot de passe',
			passwordHide: 'Masquer le mot de passe',
			expiries: ['1 heure', '4 heures', '1 jour', '3 jours', '1 semaine'],
			views: ['1 fois', '2 fois', '3 fois', '5 fois', '10 fois'],
		},
		{
			code: 'de',
			heading: 'Geheimnis teilen',
			expires: 'Läuft ab nach',
			viewsLabel: 'Kann geöffnet werden',
			passwordLabel: 'Passwort',
			passwordShow: 'Passwort anzeigen',
			passwordHide: 'Passwort ausblenden',
			expiries: ['1 Stunde', '4 Stunden', '1 Tag', '3 Tage', '1 Woche'],
			views: ['1 Mal', '2 Mal', '3 Mal', '5 Mal', '10 Mal'],
		},
		{
			code: 'pt',
			heading: 'Partilhar um segredo',
			expires: 'Expira após',
			viewsLabel: 'Pode ser aberto',
			passwordLabel: 'Palavra-passe',
			passwordShow: 'Mostrar palavra-passe',
			passwordHide: 'Ocultar palavra-passe',
			expiries: ['1 hora', '4 horas', '1 dia', '3 dias', '1 semana'],
			views: ['1 vez', '2 vezes', '3 vezes', '5 vezes', '10 vezes'],
		},
	]

	/** optionLabels trims the text of the rows the open aurora Select lists:
	 * each row carries a trailing space of its own. The query stays inside the
	 * listbox, or the native language select answers too. */
	async function optionLabels(page: Page): Promise<string[]> {
		const labels = await page
			.getByRole('listbox')
			.getByRole('option')
			.allInnerTexts()
		return labels.map((label) => label.trim())
	}

	for (const {
		code,
		heading,
		expires,
		viewsLabel,
		passwordLabel,
		passwordShow,
		passwordHide,
		expiries,
		views,
	} of languages) {
		test(`${code} interface`, async ({ page }) => {
			await page.goto('/')
			await page.getByLabel('Language').selectOption(code)
			await expect(page.getByRole('heading', { name: heading })).toBeVisible()

			// The expiry Select lists duration() in the chosen language; choosing
			// its default again closes it and leaves the form as it was.
			await touchTap(page.getByRole('button', { name: expires }))
			await expect.poll(() => optionLabels(page)).toEqual(expiries)
			await touchTap(page.getByRole('option', { name: expiries[2] ?? '' }))
			await expect(page.getByRole('listbox')).toHaveCount(0)

			// The views row is a radio group with room for it and an aurora Select
			// on a phone; both carry the plural forms.
			const radios = page.getByRole('radio')
			const select = page.getByRole('button', { name: viewsLabel })
			await expect(radios.or(select).first()).toBeVisible()
			if (await radios.count()) {
				expect(
					(await radios.allInnerTexts()).map((label) => label.trim()),
				).toEqual(views)
			} else {
				await touchTap(select)
				await expect.poll(() => optionLabels(page)).toEqual(views)
				await page.keyboard.press('Escape')
				await expect(page.getByRole('listbox')).toHaveCount(0)
			}

			// The password field eye key speaks the chosen language.
			await touchTap(page.locator('.password-toggle input'))
			await page.getByLabel(passwordLabel, { exact: true }).fill('Abcdef123!')
			const eye = page.getByRole('button', { name: passwordShow })
			await expect(eye).toBeVisible()
			await settledBox(eye)
			await touchTap(eye)
			await expect(
				page.getByRole('button', { name: passwordHide }),
			).toBeVisible()
		})
	}
})

/** settledBox waits until the element stops moving (two equal reads 50 ms
 * apart) and returns its box, so a press lands on it after a spring
 * animation. */
async function settledBox(locator: Locator) {
	await locator.waitFor({ state: 'visible' })
	// A spring may be delayed (the password eye arrives after the field): let
	// a queued delay pass before two equal reads can call it settled.
	await locator.page().waitForTimeout(200)
	let last = await locator.boundingBox()
	for (let i = 0; i < 60; i++) {
		await locator.page().waitForTimeout(50)
		const next = await locator.boundingBox()
		if (
			last &&
			next &&
			Math.abs(last.x - next.x) < 0.5 &&
			Math.abs(last.y - next.y) < 0.5
		) {
			return next
		}
		last = next
	}
	throw new Error('element kept moving')
}

/** tabTo presses Tab until the element holds the focus, proving the
 * keyboard reaches it from the top of the document. */
async function tabTo(page: Page, target: Locator): Promise<void> {
	await target.waitFor({ state: 'visible' })
	for (let i = 0; i < 25; i++) {
		await page.keyboard.press('Tab')
		if (await target.evaluate((el) => el === document.activeElement)) {
			return
		}
	}
	throw new Error('tabTo: the element never took focus')
}

test('the copy keys never carry the secret or the link in the page', async ({
	page,
}) => {
	const { link } = await createSecret(page, 'spoken aloud')
	await expect(page.locator('.row:has(#link) button')).toHaveAttribute(
		'aria-label',
		'Copy: Link to send',
	)
	await page.goto(link)
	await touchTap(page.getByRole('button', { name: 'Reveal secret' }))
	await expect(page.locator('.secret-box .real')).toHaveText('spoken aloud')
	const key = page.getByRole('button', { name: 'Copy secret', exact: true })
	await expect(key).toBeVisible()
	expect(await key.evaluate((el) => el.outerHTML)).not.toContain('spoken aloud')
})
