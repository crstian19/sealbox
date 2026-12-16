import { mkdirSync } from 'node:fs'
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
	const views = page.getByRole('radiogroup', { name: 'Can be opened' })
	if ((await views.count()) === 0) {
		// A phone-width card swaps the segmented control for a Select;
		// there is no indicator to check there.
		test.skip(true, 'a phone-width card uses a Select, not a segmented control')
	}
	await expect(views).toBeVisible()
	await expectNoGlowLine(views.locator('.ind'))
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
	const control = panel.getByRole('radiogroup', { name: 'Appearance' })
	await expect(control).toBeVisible()
	await expectNoGlowLine(control.locator('.ind'))
})

// With no glow line, the pill itself carries the selection: the scheme fills
// it with the theme primary and paints the label in on-primary, so the
// selected segment stands out in every theme colour and polarity. These tests
// read the colours the browser actually painted and check the WCAG 2.2 bars:
// the pill against the tray at 3:1 (1.4.11 non-text contrast) and every label
// at 4.5:1 against what sits behind it.

/** SHOTS_DIR is where the reference screenshots land, from
 * SEALBOX_SHOTS_DIR; unset (CI) skips them. */
const SHOTS_DIR = process.env.SEALBOX_SHOTS_DIR ?? ''

/** CONTRAST_PAIRS are the three ratios each control must clear. */
const MIN_PILL_TRAY = 3
const MIN_LABEL = 4.5

/** Preset is one brand kit the tests drive: its picker swatch and seed. */
type Preset = { id: 'terminal' | 'lacre' | 'ciruela'; seed: string }

/** PRESETS are the three brand kits, in the picker's own order. */
const PRESETS: readonly Preset[] = [
	{ id: 'terminal', seed: '#b4f23a' },
	{ id: 'lacre', seed: '#e0412f' },
	{ id: 'ciruela', seed: '#ff7a9a' },
]

/** MODES are the two polarities the appearance switch offers. */
const MODES = ['Light', 'Dark'] as const

/** Colors is one control's painted colours, normalised to opaque sRGB by
 * the canvas: computed styles can serialise oklch and color-mix, which the
 * browser parses before the pixel ever lands. */
type Colors = {
	tray: [number, number, number]
	pill: [number, number, number]
	selectedLabel: [number, number, number]
	unselectedLabel: [number, number, number]
}

/** sampleControl reads the tray, the selected pill and both label colours
 * from a live SegmentedControl (its radiogroup element). */
async function sampleControl(control: Locator): Promise<Colors> {
	await expect(control).toBeVisible()
	return control.evaluate((tray) => {
		// The labels and the pill fade to a new theme: end the fade, so the
		// colours read are the ones that stay.
		for (const animation of tray.getAnimations({ subtree: true })) {
			if (animation instanceof CSSTransition) animation.finish()
		}
		const canvas = document.createElement('canvas')
		canvas.width = 1
		canvas.height = 1
		const ctx = canvas.getContext('2d')
		if (!ctx) throw new Error('no 2d canvas')
		/** toRgb paints one CSS colour and reads the pixel back. */
		const toRgb = (color: string): [number, number, number] => {
			ctx.fillStyle = '#000000'
			ctx.fillStyle = color
			ctx.fillRect(0, 0, 1, 1)
			const [r, g, b] = ctx.getImageData(0, 0, 1, 1).data
			return [r, g, b]
		}
		const ind = tray.querySelector('.ind.plain')
		const selected = tray.querySelector('.seg.on .st')
		const unselected = tray.querySelector('.seg:not(.on) .st')
		if (!ind || !selected || !unselected) {
			throw new Error('the control has no plain pill or labels')
		}
		return {
			tray: toRgb(getComputedStyle(tray).backgroundColor),
			pill: toRgb(getComputedStyle(ind).backgroundColor),
			selectedLabel: toRgb(getComputedStyle(selected).color),
			unselectedLabel: toRgb(getComputedStyle(unselected).color),
		}
	})
}

/** luminance is the WCAG relative luminance of one opaque sRGB color. */
function luminance([r, g, b]: [number, number, number]): number {
	const channel = (value: number): number => {
		const c = value / 255
		return c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4
	}
	return 0.2126 * channel(r) + 0.7152 * channel(g) + 0.0722 * channel(b)
}

/** contrast is the WCAG 2.2 ratio between two opaque sRGB colors. */
function contrast(
	a: [number, number, number],
	b: [number, number, number],
): number {
	const [light, dark] = [luminance(a), luminance(b)].sort((x, y) => y - x)
	return (light + 0.05) / (dark + 0.05)
}

/** expectPair asserts one painted pair clears its bar, naming both colors
 * in the failure so a regression is readable at a glance. */
function expectPair(
	name: string,
	label: string,
	foreground: [number, number, number],
	background: [number, number, number],
	minimum: number,
): void {
	const ratio = contrast(foreground, background)
	expect(
		ratio,
		`${name}: ${label} contrast ${ratio.toFixed(2)}:1 (need ${minimum}:1), fg rgb(${foreground}) on bg rgb(${background})`,
	).toBeGreaterThanOrEqual(minimum)
}

/** checkControl asserts the three contrast bars on one live control and
 * returns nothing: the failure text names the pair that fell short. */
function checkContrast(name: string, colors: Colors): void {
	expectPair(
		name,
		'selected pill vs tray',
		colors.pill,
		colors.tray,
		MIN_PILL_TRAY,
	)
	expectPair(
		name,
		'selected label vs pill',
		colors.selectedLabel,
		colors.pill,
		MIN_LABEL,
	)
	expectPair(
		name,
		'unselected label vs tray',
		colors.unselectedLabel,
		colors.tray,
		MIN_LABEL,
	)
}

/** openPanel opens the theme picker. */
async function openPanel(page: import('@playwright/test').Page) {
	const trigger = page.getByRole('button', { name: 'Theme', exact: true })
	await expect(trigger).toBeVisible()
	await trigger.click()
	const panel = page.getByTestId('theme-panel')
	await expect(panel).toBeVisible()
	return panel
}

/** STYLES are the two theme styles the controls must stay readable in. */
const STYLES = ['Neutral', 'Material'] as const

/** applyTheme picks one preset, one polarity and one style, then waits for
 * the palette to land on <html>: --theme-seed and every token are written in
 * one pass. */
async function applyTheme(
	page: import('@playwright/test').Page,
	preset: Preset,
	mode: (typeof MODES)[number],
	style: (typeof STYLES)[number],
): Promise<void> {
	await page.goto('/')
	const panel = await openPanel(page)
	await page.getByTestId(`theme-preset-${preset.id}`).click()
	await expect
		.poll(() =>
			page.evaluate(() =>
				getComputedStyle(document.documentElement)
					.getPropertyValue('--theme-seed')
					.trim(),
			),
		)
		.toEqual(preset.seed)
	await panel.getByRole('radio', { name: mode, exact: true }).click()
	await expect
		.poll(() =>
			page.evaluate(
				() => getComputedStyle(document.documentElement).colorScheme,
			),
		)
		.toEqual(mode.toLowerCase())
	if (style === 'Material') {
		await panel
			.getByRole('radiogroup', { name: 'Style' })
			.getByRole('radio', { name: 'Material', exact: true })
			.click()
		await expect
			.poll(() =>
				page.evaluate(() =>
					getComputedStyle(document.documentElement)
						.getPropertyValue('--bg')
						.trim(),
				),
			)
			.not.toBe(mode === 'Dark' ? '#0a0a0a' : '#f7f7f7')
	} else {
		await expect(
			panel
				.getByRole('radiogroup', { name: 'Style' })
				.getByRole('radio', { name: 'Neutral', exact: true }),
		).toHaveAttribute('aria-checked', 'true')
	}
}

/** shot writes one reference screenshot, skipping silently when
 * SEALBOX_SHOTS_DIR is unset (CI). */
function shot(locator: Locator, file: string): Promise<Buffer | null> {
	if (!SHOTS_DIR) return Promise.resolve(null)
	try {
		mkdirSync(SHOTS_DIR, { recursive: true })
	} catch {
		return Promise.resolve(null)
	}
	return locator.screenshot({ path: `${SHOTS_DIR}/${file}` })
}

for (const preset of PRESETS) {
	for (const mode of MODES) {
		for (const style of STYLES) {
			test(`the ${preset.id} ${mode.toLowerCase()} ${style.toLowerCase()} theme keeps both segmented controls readable`, async ({
				page,
			}) => {
				test.skip(
					test.info().project.name !== 'chromium',
					'the desktop layout shows both segmented controls',
				)
				await applyTheme(page, preset, mode, style)

				// The views control on the create card.
				const views = page.getByRole('radiogroup', { name: 'Can be opened' })
				const viewsColors = await sampleControl(views)
				checkContrast(`${preset.id}/${mode}/${style} views`, viewsColors)
				await shot(
					views,
					`${preset.id}-${mode.toLowerCase()}-${style.toLowerCase()}-views.png`,
				)

				// The appearance switch inside the theme panel.
				const panel = page.getByTestId('theme-panel')
				const appearance = panel.getByRole('radiogroup', {
					name: 'Appearance',
				})
				const appearanceColors = await sampleControl(appearance)
				checkContrast(
					`${preset.id}/${mode}/${style} theme picker`,
					appearanceColors,
				)
				await shot(
					panel,
					`${preset.id}-${mode.toLowerCase()}-${style.toLowerCase()}-theme-picker.png`,
				)
			})
		}
	}
}
