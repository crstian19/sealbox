import { expect, test } from '@playwright/test'
import { chooseViews, createSecret } from './forms.ts'
import { touchTap } from './touch.ts'

/**
 * Code view on the reveal page: the secret monospaced, with its whitespace
 * kept and a number per line. Text only, whatever the secret contains.
 */

test('code view keeps the text as it was, with line numbers', async ({
	page,
}) => {
	// Tabs, spaces, a tag and a long line: the view must show them, never
	// render them, and never widen the page.
	const long = 'A'.repeat(200)
	const secret = `first line\n\tindented\n  <script>alert(1)</script>\n${long}\nlast`
	await page.goto('/')
	await page.getByLabel('Secret', { exact: true }).fill(secret)
	// Two views: the second reveal checks the remembered choice.
	await chooseViews(page, '2 times')
	await touchTap(page.getByRole('button', { name: 'Create link' }))
	await expect(
		page.getByRole('heading', { name: 'Your link is ready' }),
	).toBeVisible()
	const link = await page.locator('#link').inputValue()

	await page.goto(link)
	await touchTap(page.getByRole('button', { name: 'Reveal secret' }))
	const shown = page.locator('.secret-box .real')
	await expect(shown).toBeVisible()
	// Plain view first: no line numbers.
	await expect(page.locator('.code')).toHaveCount(0)

	await touchTap(page.getByRole('checkbox', { name: 'Code view' }))
	await expect(page.locator('.code')).toBeVisible()
	expect(await page.locator('.code-box .real').textContent()).toBe(secret)
	expect(await page.locator('.code .gutter').textContent()).toBe(
		'1\n2\n3\n4\n5',
	)
	// Text only: the tag inside the secret stays characters.
	await expect(page.locator('.code script')).toHaveCount(0)
	// The long line scrolls inside the block, not the page.
	const scrollsInside = await page.evaluate(() => {
		const block = document.querySelector('.code')
		const fits =
			(document.scrollingElement?.scrollWidth ?? 0) <= window.innerWidth
		return fits && block !== null && block.scrollWidth > block.clientWidth
	})
	expect(scrollsInside).toBe(true)

	// The choice sticks to this browser.
	expect(
		await page.evaluate(() => localStorage.getItem('sealbox.codeview')),
	).toBe('1')

	await page.goto(link)
	await touchTap(page.getByRole('button', { name: 'Reveal secret' }))
	await expect(page.locator('.code')).toBeVisible()

	// The wave covers the code text too, and only the code text: the gutter
	// stays out from under it.
	const layer = page.locator('.code-box .layer')
	await expect(layer).toHaveCount(1)
	const layerBox = await layer.boundingBox()
	const gutterBox = await page.locator('.code .gutter').boundingBox()
	expect(layerBox?.x ?? 0).toBeGreaterThanOrEqual(
		(gutterBox?.x ?? 0) + (gutterBox?.width ?? 0) - 1,
	)
	await expect(layer).toHaveCount(0)

	expect(await page.locator('.code-box .real').textContent()).toBe(secret)
})

test('code view keeps short text next to its line numbers', async ({
	page,
}) => {
	const { link } = await createSecret(page, 'a=1\nb=2')
	await page.goto(link)
	await touchTap(page.getByRole('button', { name: 'Reveal secret' }))
	await touchTap(page.getByRole('checkbox', { name: 'Code view' }))
	expect(
		(await page.locator('.code .gutter').boundingBox())?.width,
	).toBeLessThan(60)
})

test('code view keeps the line numbers in place while a long line scrolls', async ({
	page,
}) => {
	const { link } = await createSecret(page, `${'x'.repeat(2000)}\nend`)
	await page.goto(link)
	await touchTap(page.getByRole('button', { name: 'Reveal secret' }))
	await touchTap(page.getByRole('checkbox', { name: 'Code view' }))
	const before = await page.locator('.code .gutter').boundingBox()
	await page.locator('.code').evaluate((el) => {
		el.scrollLeft = el.scrollWidth
	})
	const after = await page.locator('.code .gutter').boundingBox()
	expect(Math.abs((after?.x ?? 0) - (before?.x ?? 99))).toBeLessThan(1)
})
