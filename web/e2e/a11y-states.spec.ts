import { axeScan } from './a11y-axe.ts'
import { expect, test } from './fixtures.ts'
import { createSecret } from './forms.ts'
import { touchTap } from './touch.ts'

/**
 * Axe with every rule on, including colour contrast, for the states the
 * 2026-12-16 audit named: link ready, the delete sheet, revealed with files,
 * manage, the theme panel and an open Select. Nodes axe leaves incomplete for
 * contrast are measured with computedContrast in a11y-axe.ts.
 */

test('axe finds no violations on link ready', async ({ page }) => {
	await createSecret(page, 'axe link ready')
	await expect(
		page.getByRole('heading', { name: 'Your link is ready' }),
	).toBeVisible()
	await axeScan(page, 'link ready')
})

test('axe finds no violations on the delete sheet', async ({ page }) => {
	await createSecret(page, 'axe delete sheet')
	await touchTap(page.getByRole('button', { name: 'Delete secret now' }))
	await expect(page.getByRole('dialog')).toBeVisible()
	await axeScan(page, 'delete sheet')
})

test('axe finds no violations on the revealed secret with files', async ({
	page,
}) => {
	const { link } = await createSecret(page, 'axe revealed', {
		files: [
			{ name: 'note.txt', mimeType: 'text/plain', buffer: Buffer.from('hi') },
		],
	})
	await page.goto(link)
	await touchTap(page.getByRole('button', { name: 'Reveal secret' }))
	await expect(page.locator('.secret-box .real')).toHaveText('axe revealed')
	await expect(page.locator('.file')).toHaveCount(1)
	await axeScan(page, 'revealed')
})

test('axe finds no violations on manage', async ({ page }) => {
	const { manage } = await createSecret(page, 'axe manage')
	await page.goto(manage)
	await expect(
		page.getByRole('heading', { name: 'Secret status' }),
	).toBeVisible()
	await axeScan(page, 'manage')
})

test('axe finds no violations on the theme panel', async ({ page }) => {
	await page.goto('/')
	await expect(
		page.getByRole('heading', { name: 'Share a secret' }),
	).toBeVisible()
	await page.getByTestId('theme-picker').click()
	await expect(page.getByTestId('theme-preset-blue')).toBeAttached()
	await axeScan(page, 'theme panel')
})

test('axe finds no violations on an open Select except the aurora listbox name', async ({
	page,
}) => {
	await page.goto('/')
	await expect(
		page.getByRole('heading', { name: 'Share a secret' }),
	).toBeVisible()
	await touchTap(page.getByRole('button', { name: /^Expires after/ }))
	await expect(page.getByRole('listbox')).toBeVisible()
	// aria-input-field-name is the unnamed aurora Select listbox (M5, owned
	// by aurora-ui). Any other violation still fails this scan.
	await axeScan(page, 'open Select', ['aria-input-field-name'])
})
