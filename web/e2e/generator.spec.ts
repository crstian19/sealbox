import { expect, type Locator, type Page, test } from '@playwright/test'
import { touchTap } from './touch.ts'

/**
 * The value generator in the create form. Every generated value is
 * round-tripped through the real server: what the browser drew is what the
 * recipient reads back.
 */

/** settled waits until the locator stops moving: a list opens on a spring, and
 * a tap aimed at it too early lands where the row used to be. */
async function settled(locator: Locator): Promise<void> {
	await locator.waitFor({ state: 'visible' })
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
			return
		}
		last = next
	}
	throw new Error('settled: the element kept moving')
}

/** pickOption opens an aurora Select and chooses one of its rows. */
async function pickOption(
	page: Page,
	control: string,
	option: string,
): Promise<void> {
	// The Select's accessible name carries the visible value too ("Value type:
	// Passphrase", WCAG 2.5.3), so match the label as a prefix.
	await touchTap(page.getByRole('button', { name: new RegExp(`^${control}:`) }))
	const row = page.getByRole('option', { name: option })
	await settled(row)
	await touchTap(row)
	// The list fades out for a moment after the choice and its rows still
	// swallow taps until it goes.
	await expect(page.getByRole('listbox')).toHaveCount(0)
}

/** generate presses the generator key and returns the value it filled in. */
async function generate(page: Page): Promise<string> {
	const field = page.getByLabel('Secret', { exact: true })
	await touchTap(page.getByRole('button', { name: 'Generate' }))
	await expect(field).not.toHaveValue('')
	return field.inputValue()
}

/** roundTrip creates the secret, opens the link once and returns the text the
 * recipient saw. */
async function roundTrip(page: Page, text: string): Promise<string> {
	await page.getByLabel('Secret', { exact: true }).fill(text)
	await touchTap(page.getByRole('button', { name: 'Create link' }))
	await expect(
		page.getByRole('heading', { name: 'Your link is ready' }),
	).toBeVisible()
	const link = await page.locator('#link').inputValue()
	await page.goto(link)
	await touchTap(page.getByRole('button', { name: 'Reveal secret' }))
	const shown = page.locator('.secret-box .real')
	await expect(shown).toBeVisible()
	return (await shown.textContent()) ?? ''
}

test('a generated password is created, revealed and compared', async ({
	page,
}) => {
	await page.goto('/')
	const secret = await generate(page)

	// The default kind is a 24-character password with symbols.
	expect(secret).toHaveLength(24)
	expect(secret).toMatch(/^[A-Za-z0-9!@#$%^&*()\-_=+[\]{}:;,.?/]+$/)

	expect(await roundTrip(page, secret)).toBe(secret)
})

test('length and the symbols switch shape the password', async ({ page }) => {
	await page.goto('/')

	await page.getByLabel('Length').fill('40')
	await touchTap(page.getByRole('checkbox', { name: 'Symbols' }))
	const lettersAndDigits = await generate(page)
	expect(lettersAndDigits).toHaveLength(40)
	expect(lettersAndDigits).toMatch(/^[A-Za-z0-9]{40}$/)

	// Half the length with symbols back on: the alphabet grows again.
	await page.getByLabel('Length').fill('16')
	await touchTap(page.getByRole('checkbox', { name: 'Symbols' }))
	const withSymbols = await generate(page)
	expect(withSymbols).toHaveLength(16)
})

test('the generator controls share one centre line and the range stays readable', async ({
	page,
}) => {
	test.skip(
		test.info().project.name !== 'chromium',
		'a phone stacks the generator in rows',
	)
	await page.goto('/')
	const range = page.locator('#gen-length-range')
	await expect(range).toBeVisible()
	const centres = () =>
		page.evaluate(() => {
			const middle = (selector: string) => {
				const box = document.querySelector(selector)?.getBoundingClientRect()
				return box ? box.top + box.height / 2 : Number.NaN
			}
			const line = middle('.kind-pick .tray')
			return [
				'.pick-row .key',
				'#gen-length',
				'#gen-length-range',
				'.check .toggle',
			].map((selector) => Math.abs(Math.round(middle(selector) - line)))
		})
	await expect.poll(centres).toEqual([0, 0, 0, 0])
	// The text itself, not only its box, has room.
	expect(
		await range.evaluate(
			(el) => el.clientWidth >= el.scrollWidth && el.clientWidth > 40,
		),
	).toBe(true)
})

test('the length range is described and a clamped length or word count is announced', async ({
	page,
}) => {
	await page.goto('/')
	const length = page.getByLabel('Length')
	await expect(length).toHaveAttribute('aria-describedby', 'gen-length-range')
	await expect(page.locator('#gen-length-range')).toHaveText('From 12 to 64.')
	await length.fill('3')
	await length.press('Tab')
	await expect(length).toHaveValue('12')
	const status = page.locator('.gen > [role="status"]')
	await expect(status).toHaveText('Length adjusted to 12.')

	await pickOption(page, 'Value type', 'Passphrase')
	const words = page.getByLabel('Words')
	await expect(words).toHaveAttribute('aria-describedby', 'gen-words-range')
	await expect(page.locator('#gen-words-range')).toHaveText('From 4 to 10.')
	await words.fill('2')
	await words.press('Tab')
	await expect(words).toHaveValue('4')
	await expect(status).toHaveText('Word count adjusted to 4.')
})

test('a generated passphrase is created, revealed and compared', async ({
	page,
}) => {
	await page.goto('/')
	await pickOption(page, 'Value type', 'Passphrase')

	const dashed = await generate(page)
	const words = dashed.split('-')
	expect(words).toHaveLength(6)
	for (const word of words) expect(word).toMatch(/^[a-z]{3,5}$/)

	// The separator is one of the generator's options.
	await pickOption(page, 'Separator', 'Dot')
	const dotted = await generate(page)
	expect(dotted.split('.')).toHaveLength(6)

	expect(await roundTrip(page, dotted)).toBe(dotted)
})

test('a generated API key is created, revealed and compared', async ({
	page,
}) => {
	await page.goto('/')
	await pickOption(page, 'Value type', 'API key')

	// 32 bytes as base64url: 43 characters, no padding.
	const key = await generate(page)
	expect(key).toMatch(/^[A-Za-z0-9_-]{43}$/)

	await pickOption(page, 'Format', 'Hex')
	const hex = await generate(page)
	expect(hex).toMatch(/^[0-9a-f]{64}$/)

	expect(await roundTrip(page, hex)).toBe(hex)
})

test('the generator works from the keyboard', async ({ page }) => {
	await page.goto('/')
	// Tab from the top of the document to the generate key, then press it.
	const key = page.getByRole('button', { name: 'Generate' })
	const field = page.getByLabel('Secret', { exact: true })
	await key.waitFor({ state: 'visible' })
	let reached = false
	for (let i = 0; i < 25 && !reached; i++) {
		await page.keyboard.press('Tab')
		reached = await key.evaluate((el) => el === document.activeElement)
	}
	expect(reached, 'Tab reaches the generate key').toBe(true)
	await page.keyboard.press('Enter')
	await expect(field).not.toHaveValue('')
})

test('Generate offers Undo for text the person wrote and restores it exactly', async ({
	page,
}) => {
	await page.goto('/')
	const field = page.getByLabel('Secret', { exact: true })
	const undo = page.getByRole('button', { name: 'Undo' })
	const draft = 'my own draft\nwith two lines and symbols !@#'
	await field.fill(draft)
	await expect(undo).toHaveCount(0)

	await touchTap(page.getByRole('button', { name: 'Generate' }))
	await expect(field).not.toHaveValue(draft)
	await expect(undo).toBeVisible()

	// The old text never reaches storage or the address bar.
	const snapshot = await page.evaluate(() => ({
		local: Object.entries(localStorage),
		session: Object.entries(sessionStorage),
		url: location.href,
	}))
	expect(JSON.stringify(snapshot)).not.toContain('my own draft')
	expect(JSON.stringify(snapshot)).not.toContain('with two lines')

	await touchTap(undo)
	await expect(field).toHaveValue(draft)
	await expect(undo).toHaveCount(0)
	await expect(field).toBeFocused()
	await expect(page.locator('.gen > [role="status"]')).toContainText(
		'Previous text restored.',
	)
})

test('several Generate presses keep the last text the person wrote', async ({
	page,
}) => {
	await page.goto('/')
	const field = page.getByLabel('Secret', { exact: true })
	const undo = page.getByRole('button', { name: 'Undo' })
	await field.fill('the text I typed')
	await touchTap(page.getByRole('button', { name: 'Generate' }))
	const first = await field.inputValue()
	await touchTap(page.getByRole('button', { name: 'Generate' }))
	await expect(field).not.toHaveValue(first)
	await expect(undo).toBeVisible()
	await touchTap(undo)
	await expect(field).toHaveValue('the text I typed')
})

test('there is no Undo for an empty field', async ({ page }) => {
	await page.goto('/')
	const field = page.getByLabel('Secret', { exact: true })
	await expect(field).toHaveValue('')
	await touchTap(page.getByRole('button', { name: 'Generate' }))
	await expect(field).not.toHaveValue('')
	await expect(page.getByRole('button', { name: 'Undo' })).toHaveCount(0)
})

test('editing the field removes the Undo key', async ({ page }) => {
	await page.goto('/')
	const field = page.getByLabel('Secret', { exact: true })
	const undo = page.getByRole('button', { name: 'Undo' })
	await field.fill('first draft')
	await touchTap(page.getByRole('button', { name: 'Generate' }))
	await expect(undo).toBeVisible()
	await field.fill('edited by hand')
	await expect(undo).toHaveCount(0)
})

test('creating a secret and resetting the form drop the Undo key', async ({
	page,
}) => {
	test.setTimeout(60_000)
	page.on('dialog', (dialog) => dialog.accept())
	await page.goto('/')
	const field = page.getByLabel('Secret', { exact: true })
	const undo = page.getByRole('button', { name: 'Undo' })
	await field.fill('draft before generate')
	await touchTap(page.getByRole('button', { name: 'Generate' }))
	await expect(undo).toBeVisible()
	await touchTap(page.getByRole('button', { name: 'Create link' }))
	await expect(
		page.getByRole('heading', { name: 'Your link is ready' }),
	).toBeVisible({ timeout: 20000 })
	await expect(undo).toHaveCount(0)
	await touchTap(page.getByRole('button', { name: 'Share another secret' }))
	await expect(
		page.getByRole('heading', { name: 'Share a secret' }),
	).toBeVisible()
	await expect(undo).toHaveCount(0)
	await expect(page.getByLabel('Secret', { exact: true })).toHaveValue('')
})

test('Generate after Undo can be undone again', async ({ page }) => {
	await page.goto('/')
	const field = page.getByLabel('Secret', { exact: true })
	await field.fill('kept text')
	await touchTap(page.getByRole('button', { name: 'Generate' }))
	await touchTap(page.getByRole('button', { name: 'Undo' }))
	await touchTap(page.getByRole('button', { name: 'Generate' }))
	await touchTap(page.getByRole('button', { name: 'Undo' }))
	await expect(field).toHaveValue('kept text')
})

test('Generate is ready again after a moment', async ({ page }) => {
	await page.goto('/')
	const field = page.getByLabel('Secret', { exact: true })
	const key = page.getByRole('button', { name: 'Generate' })
	await touchTap(key)
	await expect(field).not.toHaveValue('')
	const first = await field.inputValue()
	await expect(key).toHaveClass(/\bok\b/)
	await expect(key).not.toHaveClass(/\bok\b/, { timeout: 4000 })
	await touchTap(key)
	await expect(field).not.toHaveValue(first)
})
