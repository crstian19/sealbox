import { computedContrast } from './contrast.ts'
import { allowClipboard, expect, type Page, test } from './fixtures.ts'
import { answerRequest, createRequest, createSecret } from './forms.ts'
import { selectedText } from './selection.ts'
import { touchTap } from './touch.ts'

/**
 * When the browser refuses a copy, the key says how to copy by hand and the
 * text is already selected. Nothing claims Copied, and the leave guard stays
 * armed until a copy really worked.
 */

/** BY_HAND is what the key says: a touch screen has no keys to press. */
const BY_HAND = /Press Ctrl\+C to copy|Copy the selected text/

test.beforeEach(async ({ context, browserName }) => {
	await allowClipboard(context, browserName)
})

/** rejectClipboard makes every clipboard write fail, as a denied origin does. */
async function rejectClipboard(page: Page) {
	await page.addInitScript(() => {
		navigator.clipboard.writeText = () =>
			Promise.reject(new DOMException('denied', 'NotAllowedError'))
	})
}

async function create(page: Page, text: string) {
	return createSecret(page, text, { views: '2 times' })
}

test('a refused copy in a link field selects the value and keeps the guard', async ({
	page,
}) => {
	await rejectClipboard(page)
	await create(page, 'link field fallback')

	const field = page.locator('#link')
	const key = page.locator('.row:has(#link) button')
	await touchTap(key)

	await expect(key).toHaveAttribute('aria-label', BY_HAND)
	await expect(page.getByRole('button', { name: /^Copied/ })).toHaveCount(0)
	await expect(page.locator('.field:has(#link) > [role="status"]')).toHaveCount(
		0,
	)
	await expect(page.locator('.field:has(#link) [role="status"]')).toHaveCount(1)
	const selection = await field.evaluate((el: HTMLInputElement) => ({
		start: el.selectionStart,
		end: el.selectionEnd,
		length: el.value.length,
	}))
	expect(selection.start).toBe(0)
	expect(selection.end).toBe(selection.length)
	expect(selection.length).toBeGreaterThan(0)

	// The link was never copied, so leaving still asks first.
	let asked = false
	page.once('dialog', async (dialog) => {
		asked = true
		await dialog.dismiss()
	})
	await touchTap(page.getByRole('button', { name: 'Share another secret' }))
	await expect.poll(() => asked).toBe(true)
	await expect(
		page.getByRole('heading', { name: 'Your link is ready' }),
	).toBeVisible()
})

test('a successful copy is announced once, not twice', async ({ page }) => {
	await create(page, 'copy once')
	await touchTap(page.locator('.row:has(#link) button'))
	await expect(page.getByRole('button', { name: /^Copied/ })).toBeVisible()
	const field = page.locator('.field:has(#link)')
	await expect(field.locator('[role="status"]')).toHaveCount(1)
	await expect(field.locator('[role="status"]')).toHaveText('Copied')
})

test('a refused copy of the secret selects it in both views', async ({
	page,
}) => {
	await rejectClipboard(page)
	const secret = 'first line to copy\nsecond line'
	const { link } = await create(page, secret)
	await page.goto(link)
	await touchTap(page.getByRole('button', { name: 'Reveal secret' }))
	await expect(page.locator('.secret-box .real')).toHaveText(secret)

	const key = page.locator('button.ck')
	await touchTap(key)
	await expect(key).toHaveAttribute('aria-label', BY_HAND)
	await expect(page.getByRole('button', { name: /^Copied/ })).toHaveCount(0)
	expect(await selectedText(page)).toBe(secret)

	await touchTap(page.getByRole('checkbox', { name: 'Code view' }))
	await expect(page.locator('.code-box .real')).toHaveText(secret)
	await touchTap(page.locator('button.ck'))
	await expect(page.getByRole('button', { name: /^Copied/ })).toHaveCount(0)
	expect(await selectedText(page)).toBe(secret)
})

test('a refused copy of the answer selects it and says how to copy', async ({
	page,
}) => {
	await rejectClipboard(page)
	const answer = 'the answer to copy by hand'
	const { publicLink, privateLink } = await createRequest(page)
	await answerRequest(page, publicLink, answer)

	await page.goto(privateLink)
	await touchTap(page.getByRole('button', { name: 'Open the answer' }))
	await expect(page.locator('.answer-box .real')).toHaveText(answer)
	const key = page.locator('button.ck')
	await touchTap(key)
	await expect(key).toHaveAttribute('aria-label', BY_HAND)
	await expect(page.getByRole('button', { name: /^Copied/ })).toHaveCount(0)
	expect(await selectedText(page)).toBe(answer)
})

test('a refused copy names the Command key on a Mac', async ({
	page,
	isMobile,
}) => {
	test.skip(isMobile, 'a Mac has a keyboard')
	await page.addInitScript(() => {
		Object.defineProperty(navigator, 'platform', {
			configurable: true,
			get: () => 'MacIntel',
		})
		navigator.clipboard.writeText = () =>
			Promise.reject(new DOMException('denied', 'NotAllowedError'))
	})
	const { link } = await create(page, 'mac copy')
	await page.goto(link)
	await touchTap(page.getByRole('button', { name: 'Reveal secret' }))
	const key = page.locator('button.ck')
	await touchTap(key)
	await expect(key).toHaveAttribute('aria-label', /Press Cmd\+C to copy/)
})

test('a refused copy on a touch screen names no key', async ({
	page,
	isMobile,
}) => {
	test.skip(!isMobile, 'a touch screen only')
	await rejectClipboard(page)
	await create(page, 'touch copy')
	const key = page.locator('.row:has(#link) button')
	await touchTap(key)
	await expect(key).toHaveAttribute('aria-label', /Copy the selected text/)
})

for (const colorScheme of ['light', 'dark'] as const) {
	test(`the message of a refused copy can be read in ${colorScheme}`, async ({
		page,
	}) => {
		await page.emulateMedia({ colorScheme })
		await rejectClipboard(page)
		await create(page, 'readable failure')
		for (const id of ['link', 'manage']) {
			const key = page.locator(`.row:has(#${id}) button`)
			await touchTap(key)
			await expect(key).toHaveAttribute('aria-label', BY_HAND)
			// The colours fade in: read the ones that stay.
			await key.evaluate((el) => {
				for (const a of el.getAnimations({ subtree: true }))
					if (a instanceof CSSTransition) a.finish()
			})
			const { text, fill } = await key.evaluate((el) => {
				const { color, backgroundColor } = getComputedStyle(el)
				return { text: color, fill: backgroundColor }
			})
			const ratio = await computedContrast(page, text, fill)
			expect(
				ratio,
				`${id}: ${text} on ${fill} is ${ratio.toFixed(2)}:1`,
			).toBeGreaterThanOrEqual(4.5)
		}
	})
}
