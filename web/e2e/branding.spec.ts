import { expect, test } from './fixtures.ts'

// The branded e2e instance runs with SEALBOX_BRAND_NAME=Acme Corp, a brand CSS
// file, and two footer links (see playwright.config.ts). The sealbox signature
// must stay visible on every instance (PRODUCT.md brand commitments).

test('brand name replaces the instance title', async ({ page }) => {
	await page.goto('/')
	// The document title names the page and the instance (WCAG 2.4.2).
	await expect(page).toHaveTitle('Share a secret · Acme Corp')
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
	// The brand CSS sets --brand to oklch(0.52 0.19 145) — a green, not the
	// default blue-violet — and the palette is generated from it: the accent
	// the aurora keys light up with is green, never the default.
	// The palette is generated from --brand once the brand stylesheet is in
	// place, so wait for the seed token before reading the accent.
	await expect
		.poll(() =>
			page.evaluate(() =>
				getComputedStyle(document.documentElement)
					.getPropertyValue('--theme-seed')
					.trim(),
			),
		)
		.toMatch(/^#[0-9a-f]{6}$/)
	const brand = await page.evaluate(() =>
		getComputedStyle(document.documentElement)
			.getPropertyValue('--aurora-accent')
			.trim(),
	)
	expect(brand).toMatch(/^#[0-9a-f]{6}$/)
	const [r, g, b] = [1, 3, 5].map((i) =>
		Number.parseInt(brand.slice(i, i + 2), 16),
	)
	expect(g, `--aurora-accent ${brand} follows the green brand`).toBeGreaterThan(
		r ?? 0,
	)
	expect(g).toBeGreaterThan(b ?? 0)
})

test('a brand stylesheet that arrives late still paints its colour', async ({
	page,
}) => {
	// The first paint times out before the stylesheet arrives; when it does
	// arrive, the palette must follow it instead of keeping the fallback.
	await page.route('**/brand.css', async (route) => {
		await new Promise((resolve) => setTimeout(resolve, 1500))
		await route.continue()
	})
	await page.goto('/', { waitUntil: 'domcontentloaded' })
	await page.waitForFunction(() =>
		Boolean(
			document.querySelector<HTMLLinkElement>('link[href="/brand.css"]')?.sheet,
		),
	)
	await expect
		.poll(() =>
			page.evaluate(() =>
				getComputedStyle(document.documentElement)
					.getPropertyValue('--theme-seed')
					.trim(),
			),
		)
		.toBe('#008200')
	const tokens = await page.evaluate(() => {
		const style = getComputedStyle(document.documentElement)
		return {
			accent: style.getPropertyValue('--aurora-accent').trim(),
			brand: style.getPropertyValue('--brand').trim(),
		}
	})
	expect(tokens.accent).toMatch(/^#[0-9a-f]{6}$/)
	const [r, g, b] = [1, 3, 5].map((i) =>
		Number.parseInt(tokens.accent.slice(i, i + 2), 16),
	)
	expect(
		g,
		`--aurora-accent ${tokens.accent} follows the green brand`,
	).toBeGreaterThan(r ?? 0)
	expect(g).toBeGreaterThan(b ?? 0)
	expect(tokens.brand).not.toBe('#4e56d3')
})
