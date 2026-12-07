import { expect, type Locator, type Page, test } from '@playwright/test'
import { touchTap } from './touch.ts'

async function create(
	page: Page,
	text: string,
	opts: { views?: string; password?: string } = {},
) {
	await page.goto('/')
	await page.getByLabel('Secret', { exact: true }).fill(text)
	if (opts.views)
		// The views choice is an aurora SegmentedControl: a row of tabs that
		// keeps the accessible name of the option as its tab label.
		await touchTap(page.getByRole('tab', { name: opts.views }))
	if (opts.password) {
		await touchTap(page.getByText('Password').first())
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
	await expect(page.locator('#secret-text')).toHaveText(secret)
	await expect(page.getByText('This was the last view')).toBeVisible()

	await page.goto(link)
	await expect(
		page.getByRole('heading', { name: 'This secret is not available' }),
	).toBeVisible()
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
	await expect(page.locator('#secret-text')).toHaveText('preview-safe')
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
	await page.getByLabel('Password').fill('correct horse')
	await touchTap(page.getByRole('button', { name: 'Reveal secret' }))
	await expect(page.locator('#secret-text')).toHaveText('behind a password')
})

test('split delivery: link without key asks for the key', async ({ page }) => {
	const { linkNoKey, key } = await create(page, 'two channels')
	await page.goto(linkNoKey)
	await page.getByLabel('Key').fill('not a key')
	await touchTap(page.getByRole('button', { name: 'Continue' }))
	await expect(page.getByText('does not look like a sealbox key')).toBeVisible()
	await page.getByLabel('Key').fill(key)
	await touchTap(page.getByRole('button', { name: 'Continue' }))
	await touchTap(page.getByRole('button', { name: 'Reveal secret' }))
	await expect(page.locator('#secret-text')).toHaveText('two channels')
})

test('manage link shows the status and deletes the secret', async ({
	page,
}) => {
	const { link, manage } = await create(page, 'managed', { views: '2 times' })
	await page.goto(manage)
	await expect(page.getByText('Not opened yet')).toBeVisible()

	await page.goto(link)
	await touchTap(page.getByRole('button', { name: 'Reveal secret' }))
	await expect(page.locator('#secret-text')).toHaveText('managed')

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

test('Spanish interface', async ({ page }) => {
	await page.goto('/')
	await page.getByLabel('Language').selectOption('es')
	await expect(
		page.getByRole('heading', { name: 'Comparte un secreto' }),
	).toBeVisible()
})

/** settledBox waits until the element stops moving (two equal reads 50 ms
 * apart) and returns its box, so a press lands on it after a spring
 * animation. */
async function settledBox(locator: Locator) {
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
			return next
		}
		last = next
	}
	throw new Error('element kept moving')
}
