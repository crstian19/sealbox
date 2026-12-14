import { expect, type Page, test } from './fixtures.ts'

// The locked instance runs with SEALBOX_THEME_PICKER=false and
// SEALBOX_BRAND_PRESET=lacre: no picker, and a stored choice cannot change
// the palette away from the env preset.

/** token reads one custom property the palette set on <html>. */
async function token(page: Page, name: string): Promise<string> {
	return page.evaluate(
		(property) =>
			getComputedStyle(document.documentElement)
				.getPropertyValue(property)
				.trim(),
		name,
	)
}

test('picker disabled locks the palette to the env preset', async ({
	page,
}) => {
	// Pretend an earlier visit stored another colour. The locked instance
	// must ignore it and keep the lacre preset from the environment.
	await page.addInitScript(() => {
		localStorage.setItem(
			'sealbox.theme',
			JSON.stringify({ seed: '#0b57d0', mode: 'system', style: 'neutral' }),
		)
	})
	await page.goto('/')
	await expect(page.getByTestId('theme-picker')).toHaveCount(0)
	await expect.poll(() => token(page, '--theme-seed')).toBe('#e0412f')
	// The env also locks the style to Material: the stored neutral style is
	// ignored and the lacre surface keeps its tint.
	await expect.poll(() => token(page, '--bg')).toBe('#fff8f6')
	await expect
		.poll(() =>
			page.evaluate(() => {
				const flipper = document.querySelector(
					'header a.brand svg [data-part="flipper"]',
				)
				const probe = document.createElement('span')
				probe.style.color = 'var(--color-primary)'
				document.body.append(probe)
				const primary = getComputedStyle(probe).color
				probe.remove()
				return getComputedStyle(flipper as Element).fill === primary
			}),
		)
		.toBe(true)
})
