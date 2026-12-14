import type { Locator } from '@playwright/test'
import { expect, test } from './fixtures.ts'

// aurora's SegmentedControl draws a glow line under the selected segment by
// default ('line'); both controls in the app pass indicator="plain", which
// keeps the pill and its highlight without that line. The line is an inset
// shadow with a negative y offset, so the check reads the computed box-shadow
// of the indicator and fails on any inset shadow hanging below it.

/** expectNoGlowLine asserts the indicator paints no inset shadow with a
 * negative y offset (the 'line' glow under the selected segment). */
async function expectNoGlowLine(indicator: Locator): Promise<void> {
	await expect(indicator).toBeAttached()
	const shadows = await indicator.evaluate((el) =>
		getComputedStyle(el).boxShadow.split(/,(?![^()]*\))/),
	)
	// A painted indicator always reports something; an empty 'none' would
	// hide a mounting race behind a pass.
	expect(
		shadows.join(' ').trim(),
		'the indicator paints a box-shadow',
	).not.toBe('none')
	for (const shadow of shadows) {
		if (!shadow.includes('inset')) continue
		// Chrome serialises each shadow as "color <x>px <y>px <blur>px ...
		// inset": the two offsets after the colour are x and y.
		const offsets = shadow
			.match(/-?\d*\.?\d+px/g)
			?.map((value) => Number.parseFloat(value))
		expect(
			offsets?.length ?? 0,
			`malformed shadow: '${shadow.trim()}'`,
		).toBeGreaterThanOrEqual(2)
		expect(
			offsets[1],
			`no glow line below the selected segment (found '${shadow.trim()}')`,
		).toBeGreaterThanOrEqual(0)
	}
}

test('the views control has no glow line under the selected option', async ({
	page,
}) => {
	await page.goto('/')
	const tabs = page.getByRole('tablist', { name: 'Can be opened' })
	if ((await tabs.count()) === 0) {
		// A phone-width card swaps the segmented control for a Select;
		// there is no indicator to check there.
		test.skip()
	}
	await expect(tabs).toBeVisible()
	await expectNoGlowLine(tabs.locator('.ind'))
})

test('the theme picker has no glow line under the selected appearance', async ({
	page,
}) => {
	await page.goto('/')
	const trigger = page.getByRole('button', { name: 'Theme', exact: true })
	await expect(trigger).toBeVisible()
	await trigger.click()
	const panel = page.getByTestId('theme-panel')
	await expect(panel).toBeVisible()
	const control = panel.getByRole('tablist', { name: 'Appearance' })
	await expect(control).toBeVisible()
	await expectNoGlowLine(control.locator('.ind'))
})
