import { expect, test } from '@playwright/test'

// The branded e2e instance runs with SEALBOX_BRAND_NAME=Acme Corp, a brand CSS
// file, and two footer links (see playwright.config.ts). The sealbox signature
// must stay visible on every instance (PRODUCT.md brand commitments).

test('brand name replaces the instance title', async ({ page }) => {
	await page.goto('/')
	await expect(page).toHaveTitle('Acme Corp')
	await expect(page.getByRole('link', { name: 'Acme Corp' })).toBeVisible()
})

test('footer links are rendered with rel noopener noreferrer', async ({
	page,
}) => {
	await page.goto('/')
	const privacy = page.getByRole('link', { name: 'Privacy' })
	await expect(privacy).toBeVisible()
	await expect(privacy).toHaveAttribute('href', 'https://acme.example/legal')
	await expect(privacy).toHaveAttribute('rel', /noopener/)
	await expect(privacy).toHaveAttribute('rel', /noreferrer/)
	const status = page.getByRole('link', { name: 'Status' })
	await expect(status).toBeVisible()
	await expect(status).toHaveAttribute('href', 'https://status.acme.example')
})

test('sealbox signature stays visible on a branded instance', async ({
	page,
}) => {
	await page.goto('/')
	const sig = page.locator('a.sig')
	await expect(sig).toBeVisible()
	await expect(sig).toHaveAttribute('href', 'https://sealbox.fyi')
	await expect(sig).toContainText('sealbox')
})

test('brand css overrides the accent colour', async ({ page }) => {
	await page.goto('/')
	const color = await page
		.locator('.key-primary .key')
		.first()
		.evaluate((el) => getComputedStyle(el).backgroundColor)
	// The brand CSS sets --brand to oklch(0.52 0.19 145) — a green, not the
	// default blue-violet. The computed rgb must differ from the default accent.
	expect(color).not.toBe('rgb(78, 86, 211)') // default --brand oklch(0.52 0.19 275)
})
