import { expect, type Page, test } from '@playwright/test'

async function create(
	page: Page,
	text: string,
	opts: { views?: string; password?: string } = {},
) {
	await page.goto('/')
	await page.getByLabel('Secret', { exact: true }).fill(text)
	if (opts.views)
		await page.getByLabel('Can be opened').selectOption({ label: opts.views })
	if (opts.password) {
		await page.getByText('Password').first().click()
		await page.getByLabel('Password', { exact: true }).fill(opts.password)
	}
	await page.getByRole('button', { name: 'Create link' }).click()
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
	await page.getByRole('button', { name: 'Reveal secret' }).click()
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
	await page.getByRole('button', { name: 'Reveal secret' }).click()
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
	await page.getByRole('button', { name: 'Reveal secret' }).click()
	await expect(page.getByText('That password did not work')).toBeVisible()
	await page.getByLabel('Password').fill('correct horse')
	await page.getByRole('button', { name: 'Reveal secret' }).click()
	await expect(page.locator('#secret-text')).toHaveText('behind a password')
})

test('split delivery: link without key asks for the key', async ({ page }) => {
	const { linkNoKey, key } = await create(page, 'two channels')
	await page.goto(linkNoKey)
	await page.getByLabel('Key').fill('not a key')
	await page.getByRole('button', { name: 'Continue' }).click()
	await expect(page.getByText('does not look like a sealbox key')).toBeVisible()
	await page.getByLabel('Key').fill(key)
	await page.getByRole('button', { name: 'Continue' }).click()
	await page.getByRole('button', { name: 'Reveal secret' }).click()
	await expect(page.locator('#secret-text')).toHaveText('two channels')
})

test('manage link shows the status and deletes the secret', async ({
	page,
}) => {
	const { link, manage } = await create(page, 'managed', { views: '2 times' })
	await page.goto(manage)
	await expect(page.getByText('Not opened yet')).toBeVisible()

	await page.goto(link)
	await page.getByRole('button', { name: 'Reveal secret' }).click()
	await expect(page.locator('#secret-text')).toHaveText('managed')

	await page.goto(manage)
	await expect(page.getByText('1 / 2')).toBeVisible()
	await page.getByRole('button', { name: 'Delete secret now' }).click()
	await page.getByRole('button', { name: 'Yes, delete it' }).click()
	await expect(page.getByText('Deleted').first()).toBeVisible()

	await page.goto(link)
	await expect(
		page.getByRole('heading', { name: 'This secret is not available' }),
	).toBeVisible()
})

test.describe('interface languages', () => {
	// expiries holds the option labels duration() must produce: 1 hour,
	// 4 hours, 1 day, 3 days, 1 week. views holds the plural forms for
	// 1, 2, 3, 5 and 10 openings.
	const languages = [
		{
			code: 'es',
			heading: 'Comparte un secreto',
			expiries: ['1 hora', '4 horas', '1 día', '3 días', '1 semana'],
			views: ['1 vez', '2 veces', '3 veces', '5 veces', '10 veces'],
		},
		{
			code: 'fr',
			heading: 'Partagez un secret',
			expiries: ['1 heure', '4 heures', '1 jour', '3 jours', '1 semaine'],
			views: ['1 fois', '2 fois', '3 fois', '5 fois', '10 fois'],
		},
		{
			code: 'de',
			heading: 'Geheimnis teilen',
			expiries: ['1 Stunde', '4 Stunden', '1 Tag', '3 Tage', '1 Woche'],
			views: ['1 Mal', '2 Mal', '3 Mal', '5 Mal', '10 Mal'],
		},
		{
			code: 'pt',
			heading: 'Partilhar um segredo',
			expiries: ['1 hora', '4 horas', '1 dia', '3 dias', '1 semana'],
			views: ['1 vez', '2 vezes', '3 vezes', '5 vezes', '10 vezes'],
		},
	]

	for (const { code, heading, expiries, views } of languages) {
		test(`${code} interface`, async ({ page }) => {
			await page.goto('/')
			await page.getByLabel('Language').selectOption(code)
			await expect(page.getByRole('heading', { name: heading })).toBeVisible()
			await expect(page.locator('#expiry option')).toHaveText(expiries)
			await expect(page.locator('#views option')).toHaveText(views)
		})
	}
})
