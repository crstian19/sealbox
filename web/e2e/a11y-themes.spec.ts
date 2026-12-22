import { axeScan } from './a11y-axe.ts'
import { computedContrast } from './contrast.ts'
import { expect, type Page, test } from './fixtures.ts'
import { touchTap } from './touch.ts'

// Every colour the picker offers, plus the extremes a person can type in, in
// both polarities and both styles. Axe covers the text; the parts it cannot
// judge (control borders, the focus ring, icons, the main key) are measured
// here against the WCAG 2.2 bars.

const SEEDS = {
	terminal: '#b4f23a',
	lacre: '#e0412f',
	ciruela: '#ff7a9a',
	brand: null,
	blue: '#0b57d0',
	teal: '#00796b',
	amber: '#b26a00',
	violet: '#6750a4',
	'custom white': '#ffffff',
	'custom black': '#000000',
	'custom yellow': '#ffff00',
	'custom grey': '#808080',
} as const

/** useTheme stores a choice before the page loads, like an earlier visit. */
async function useTheme(
	page: Page,
	choice: { seed: string | null; mode: string; style: string },
): Promise<void> {
	await page.addInitScript(
		(value) => localStorage.setItem('sealbox.theme', value),
		JSON.stringify(choice),
	)
}

/** paint reads one computed colour of an element. */
function paint(page: Page, selector: string, property: string) {
	return page
		.locator(selector)
		.first()
		.evaluate(
			(el, name) => getComputedStyle(el).getPropertyValue(name),
			property,
		)
}

for (const [name, seed] of Object.entries(SEEDS)) {
	test(`the ${name} theme is accessible in every mode and style`, async ({
		browser,
		csp,
	}) => {
		test.skip(
			test.info().project.name !== 'chromium',
			'the palette does not depend on the viewport',
		)
		test.setTimeout(90_000)
		for (const mode of ['light', 'dark']) {
			for (const style of ['neutral', 'material']) {
				const where = `${name}/${mode}/${style}`
				const context = await csp.context(browser, { reducedMotion: 'reduce' })
				const page = await context.newPage()
				await useTheme(page, { seed, mode, style })
				await page.goto('/')
				await expect(page.getByTestId('create-submit')).toBeVisible()
				await expect.poll(() => paint(page, 'html', 'color-scheme')).toBe(mode)

				/** clears asserts one painted pair against its bar. */
				const clears = async (
					what: string,
					a: string,
					b: string,
					bar: number,
				): Promise<void> => {
					const ratio = await computedContrast(page, a, b)
					expect
						.soft(ratio, `${where}: ${what} is ${ratio.toFixed(2)}:1`)
						.toBeGreaterThanOrEqual(bar)
				}

				// The empty form: the main key waits in its tint.
				await axeScan(page, `${where} empty form`)
				const main = '[data-testid="create-submit"] .key'
				await clears(
					'waiting main key label',
					await paint(page, main, 'color'),
					await paint(page, main, 'background-color'),
					4.5,
				)
				const toggle = '[data-testid="theme-toggle"]'
				const ground = await paint(page, 'html', '--bg')
				await clears(
					'toggle icon',
					await paint(page, toggle, 'color'),
					await paint(page, toggle, 'background-color'),
					3,
				)
				await clears(
					'toggle border',
					await paint(page, toggle, 'border-top-color'),
					ground,
					3,
				)
				const card = await paint(page, '.card', 'background-color')
				await clears(
					'field border',
					await paint(page, '#secret', 'border-top-color'),
					card,
					3,
				)
				await clears(
					'switch border',
					await paint(page, '.password-toggle .toggle', 'border-top-color'),
					card,
					3,
				)

				// Keyboard focus shows the ring and the tooltip.
				await page.locator('.recent').focus()
				await page.keyboard.press('Tab')
				await expect(page.locator(toggle)).toBeFocused()
				await clears(
					'focus ring',
					await paint(page, toggle, 'outline-color'),
					ground,
					3,
				)
				const tip = page.getByTestId('tooltip').first()
				await expect(tip).toBeVisible()
				await clears(
					'tooltip text',
					await paint(page, '.bubble', 'color'),
					await paint(page, '.bubble', 'background-color'),
					4.5,
				)

				// Ready to send: the filled key against its label and its card.
				await page.getByLabel('Secret', { exact: true }).fill('theme audit')
				const fill = await paint(page, main, 'background-color')
				await clears(
					'main key label',
					await paint(page, main, 'color'),
					fill,
					4.5,
				)
				await clears('main key fill', fill, card, 3)

				await page.getByTestId('theme-picker').click()
				await expect(page.getByTestId('theme-preset-blue')).toBeVisible()
				await axeScan(page, `${where} theme panel`)
				await page.keyboard.press('Escape')

				// A failure: the alert and the two keys that share the row.
				await page.route('**/api/secrets', (route) =>
					route.fulfill({ status: 503, json: { status: 503 } }),
				)
				await touchTap(page.getByRole('button', { name: 'Create link' }))
				await expect(page.locator('.key.retry')).toBeVisible()
				await axeScan(page, `${where} failed create`)
				await page.unroute('**/api/secrets')
				await touchTap(page.locator('.key.retry'))
				await expect(
					page.getByRole('heading', { name: 'Your link is ready' }),
				).toBeVisible()
				await axeScan(page, `${where} link ready`)
				await context.close()
			}
		}
	})
}
