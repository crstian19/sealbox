import { BRAND_PRESET_SEEDS } from '../src/lib/theme/presets.ts'
import { expect, type Page, test } from './fixtures.ts'

// The visual half of the accessibility work: type scale, control borders and
// targets. The rule each test encodes is read from rendered styles, not from
// source, so a regression in a token or a component style fails the same way
// the audit measured it.

/** applied waits for the generated palette to land on <html>. */
async function applied(page: Page): Promise<void> {
	await expect
		.poll(() =>
			page.evaluate(() =>
				getComputedStyle(document.documentElement)
					.getPropertyValue('--theme-seed')
					.trim(),
			),
		)
		.toMatch(/^#[0-9a-f]{6}$/)
}

/** settle waits for the finite transitions the theme repaint starts. */
async function settle(page: Page): Promise<void> {
	await page.evaluate(async () => {
		const finite = document.getAnimations().filter((animation) => {
			const timing = animation.effect?.getComputedTiming()
			return (
				timing !== undefined &&
				Number.isFinite(timing.endTime ?? Number.POSITIVE_INFINITY)
			)
		})
		await Promise.all(
			finite.map((animation) => animation.finished.catch(() => undefined)),
		)
	})
}

/** rgbContrast reads two computed colours through a canvas and returns their
 * WCAG ratio, so oklch() and rgb() serialise the same way. */
async function computedContrast(
	page: Page,
	foreground: string,
	background: string,
): Promise<number> {
	return page.evaluate(
		({ foreground, background }) => {
			const canvas = document.createElement('canvas')
			canvas.width = 1
			canvas.height = 1
			const ctx = canvas.getContext('2d')
			if (!ctx) throw new Error('no 2d canvas')
			const rgb = (color: string): [number, number, number] => {
				ctx.fillStyle = '#000000'
				ctx.fillStyle = color
				ctx.fillRect(0, 0, 1, 1)
				const [r, g, b] = ctx.getImageData(0, 0, 1, 1).data
				return [r ?? 0, g ?? 0, b ?? 0]
			}
			const luminance = ([r, g, b]: [number, number, number]): number => {
				const channel = (value: number): number => {
					const c = value / 255
					return c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4
				}
				return 0.2126 * channel(r) + 0.7152 * channel(g) + 0.0722 * channel(b)
			}
			const [lighter, darker] = [
				luminance(rgb(foreground)),
				luminance(rgb(background)),
			].sort((a, b) => b - a)
			return ((lighter ?? 1) + 0.05) / ((darker ?? 0) + 0.05)
		},
		{ foreground, background },
	)
}

test('typography is rem-based, no visible text drops below 14 px and controls use 16 px', async ({
	page,
}) => {
	test.skip(
		test.info().project.name !== 'chromium',
		'one viewport covers both projects',
	)
	await page.setViewportSize({ width: 1440, height: 900 })
	await page.goto('/')
	await expect(
		page.getByRole('heading', { name: 'Share a secret' }),
	).toBeVisible()
	// The file hint it measures appears once the limits have loaded.
	await expect(page.locator('.hint').first()).toBeVisible()
	await applied(page)
	await settle(page)

	const result = await page.evaluate(() => {
		const small: string[] = []
		for (const el of document.querySelectorAll('body *')) {
			if (['SCRIPT', 'STYLE', 'SVG', 'PATH'].includes(el.tagName)) continue
			const hasText = [...el.childNodes].some(
				(node) => node.nodeType === 3 && node.textContent?.trim(),
			)
			if (!hasText) continue
			const rect = el.getBoundingClientRect()
			const style = getComputedStyle(el)
			if (
				rect.width <= 1 ||
				rect.height <= 1 ||
				style.display === 'none' ||
				style.visibility === 'hidden'
			)
				continue
			const size = Number.parseFloat(style.fontSize)
			if (size < 14) {
				small.push(
					`${el.tagName}.${String(el.className)} ${size}px "${el.textContent?.trim().slice(0, 30)}"`,
				)
			}
		}
		const fontSize = (selector: string) => {
			const el = document.querySelector(selector)
			return el ? getComputedStyle(el).fontSize : null
		}
		return {
			small,
			html: getComputedStyle(document.documentElement).fontSize,
			body: getComputedStyle(document.body).fontSize,
			textScale: document
				.querySelector('meta[name="text-scale"]')
				?.getAttribute('content'),
			label: fontSize('.field-label'),
			createKey: fontSize('[data-testid="create-submit"] button'),
			hint: fontSize('.hint'),
			shortcut: fontSize('.shortcut'),
			footer: fontSize('footer'),
			input: fontSize('.input'),
			textarea: fontSize('.textarea'),
			select: fontSize('.lang-select'),
			cardWidth: document.querySelector('.card')?.getBoundingClientRect().width,
		}
	})

	expect(result.small, 'no visible text below 14 px').toEqual([])
	expect(result.html).toBe('16px')
	expect(result.body).toBe('16px')
	expect(result.textScale).toBe('scale')
	for (const value of [
		result.label,
		result.hint,
		result.shortcut,
		result.footer,
	]) {
		expect(Number.parseFloat(value ?? '0')).toBeGreaterThanOrEqual(14)
	}
	for (const value of [result.input, result.textarea, result.select]) {
		expect(Number.parseFloat(value ?? '0')).toBeGreaterThanOrEqual(16)
	}
	expect(
		Number.parseFloat(result.createKey ?? '0'),
		'aurora key text is 16 px',
	).toBe(16)
	expect(result.cardWidth ?? 0).toBeLessThanOrEqual(1080)
})

test('control borders, the theme trigger and swatches clear 3:1 and 44 px', async ({
	page,
}) => {
	test.skip(
		test.info().project.name !== 'chromium',
		'one viewport walk covers both projects',
	)

	for (const style of ['Neutral', 'Material'] as const) {
		for (const scheme of ['light', 'dark'] as const) {
			await page.emulateMedia({ colorScheme: scheme })
			await page.goto('/')
			await expect(
				page.getByRole('heading', { name: 'Share a secret' }),
			).toBeVisible()
			await applied(page)
			if (style === 'Material') {
				await page.getByTestId('theme-picker').click()
				const panel = page.getByTestId('theme-panel')
				await expect(panel).toBeVisible()
				await panel
					.getByRole('radiogroup', { name: 'Style' })
					.getByRole('radio', { name: 'Material', exact: true })
					.click()
				await page.keyboard.press('Escape')
				await expect(panel).toBeHidden()
			}
			await settle(page)

			const input = await page.evaluate(() => {
				const field = document.querySelector('.textarea')
				if (!field) throw new Error('no textarea')
				const style = getComputedStyle(field)
				const card = getComputedStyle(
					document.querySelector('.card') as Element,
				)
				const root = getComputedStyle(document.documentElement)
				return {
					border: style.borderTopColor,
					background: card.backgroundColor,
					height: field.getBoundingClientRect().height,
					seed: root.getPropertyValue('--theme-seed').trim(),
					token: root.getPropertyValue('--control-border').trim(),
				}
			})
			expect(input.height).toBeGreaterThanOrEqual(44)
			const inputContrast = await computedContrast(
				page,
				input.border,
				input.background,
			)
			expect(
				inputContrast,
				`${scheme} control border ${input.border} on ${input.background} (${inputContrast.toFixed(2)}:1) seed=${input.seed} token=${input.token}`,
			).toBeGreaterThanOrEqual(3)

			const trigger = page.getByTestId('theme-picker')
			const triggerBox = await trigger.boundingBox()
			expect(triggerBox?.width).toBeGreaterThanOrEqual(44)
			expect(triggerBox?.height).toBeGreaterThanOrEqual(44)
			const triggerColors = await trigger.evaluate((el) => {
				const style = getComputedStyle(el)
				const page = getComputedStyle(document.documentElement)
				return {
					border: style.borderTopColor,
					background: page.backgroundColor,
				}
			})
			expect(
				await computedContrast(
					page,
					triggerColors.border,
					triggerColors.background,
				),
				`${scheme} theme trigger boundary against the page`,
			).toBeGreaterThanOrEqual(3)

			await trigger.click()
			const panel = page.getByTestId('theme-panel')
			await expect(panel).toBeVisible()
			await expect(page.getByTestId('theme-preset-blue')).toBeAttached()

			const swatches = await page.evaluate(() => {
				const panel = document.querySelector('[data-testid="theme-panel"]')
				if (!panel) throw new Error('no theme panel')
				const panelBackground = getComputedStyle(panel).backgroundColor
				return [...document.querySelectorAll('.swatch')].map((swatch) => {
					const rect = swatch.getBoundingClientRect()
					const style = getComputedStyle(swatch)
					const ring = style.boxShadow.match(/rgba?\([^)]*\)/)?.[0] ?? ''
					return {
						id: swatch.getAttribute('data-testid'),
						width: rect.width,
						height: rect.height,
						background: style.backgroundColor,
						ring,
						panelBackground,
					}
				})
			})
			expect(swatches.map((swatch) => swatch.id)).toEqual([
				'theme-preset-terminal',
				'theme-preset-lacre',
				'theme-preset-ciruela',
				'theme-preset-brand',
				'theme-preset-blue',
				'theme-preset-teal',
				'theme-preset-amber',
				'theme-preset-violet',
			])
			const backgrounds = swatches.map((swatch) => swatch.background)
			expect(
				new Set(backgrounds).size,
				'every swatch paints a distinct colour',
			).toBe(backgrounds.length)
			for (const swatch of swatches) {
				expect(swatch.width, `${swatch.id} width`).toBeGreaterThanOrEqual(44)
				expect(swatch.height, `${swatch.id} height`).toBeGreaterThanOrEqual(44)
				expect(swatch.ring, `${swatch.id} has a boundary ring`).not.toBe('')
				expect(
					await computedContrast(page, swatch.ring, swatch.panelBackground),
					`${scheme} ${swatch.id} boundary against the panel`,
				).toBeGreaterThanOrEqual(3)
			}
			const colour = await page.getByTestId('theme-custom').boundingBox()
			expect(colour?.height).toBeGreaterThanOrEqual(44)

			await page.keyboard.press('Escape')
			await expect(panel).toBeHidden()
		}
	}

	// Phone layout: the two-row header still keeps every control a 44 px target
	// and stops the panel from covering the controls that open it.
	await page.setViewportSize({ width: 390, height: 844 })
	await page.goto('/')
	await expect(
		page.getByRole('heading', { name: 'Share a secret' }),
	).toBeVisible()
	await applied(page)
	await settle(page)
	await page.getByTestId('theme-picker').click()
	await expect(page.getByTestId('theme-panel')).toBeVisible()
	await expect(page.getByTestId('theme-preset-blue')).toBeAttached()
	const mobile = await page.evaluate(() => {
		const box = (selector: string) => {
			const el = document.querySelector(selector)
			if (!el) return null
			const rect = el.getBoundingClientRect()
			return {
				width: rect.width,
				height: rect.height,
				top: rect.top,
				bottom: rect.bottom,
			}
		}
		return {
			recent: box('[data-testid="recent-link"]'),
			trigger: box('[data-testid="theme-picker"]'),
			language: box('.lang-select'),
			footerLinks: [...document.querySelectorAll('footer a')].map((link) => {
				const rect = link.getBoundingClientRect()
				return { width: rect.width, height: rect.height }
			}),
			swatches: [...document.querySelectorAll('.swatch')].map((swatch) => {
				const rect = swatch.getBoundingClientRect()
				return { width: rect.width, height: rect.height }
			}),
			header: box('header'),
			panel: box('[data-testid="theme-panel"]'),
			overflow:
				(document.scrollingElement?.scrollWidth ?? 0) - window.innerWidth,
		}
	})
	for (const [name, target] of [
		['Recent', mobile.recent],
		['theme trigger', mobile.trigger],
		['language', mobile.language],
		...mobile.footerLinks.map((target, i) => [`footer link ${i}`, target]),
		...mobile.swatches.map((target, i) => [`swatch ${i}`, target]),
	] as const) {
		expect(target, `${name} has a box`).not.toBeNull()
		expect(target?.width ?? 0, `${name} width`).toBeGreaterThanOrEqual(44)
		expect(target?.height ?? 0, `${name} height`).toBeGreaterThanOrEqual(44)
	}
	expect(mobile.overflow).toBeLessThanOrEqual(0)
	expect(mobile.panel?.top ?? 0).toBeGreaterThanOrEqual(
		mobile.header?.bottom ?? 0,
	)
})

test('CopyField keeps a visible focus outline and its value is 16 px', async ({
	page,
}) => {
	test.skip(
		test.info().project.name !== 'chromium',
		'one viewport covers both projects',
	)
	await page.setViewportSize({ width: 1440, height: 900 })
	await page.goto('/')
	await expect(
		page.getByRole('heading', { name: 'Share a secret' }),
	).toBeVisible()
	await page.getByLabel('Secret', { exact: true }).fill('focus ring check')
	await page.getByRole('button', { name: 'Create link' }).click()
	await expect(
		page.getByRole('heading', { name: 'Your link is ready' }),
	).toBeVisible()

	const input = page.locator('#link')
	await input.focus()
	const style = await input.evaluate((el) => {
		const computed = getComputedStyle(el)
		return {
			fontSize: computed.fontSize,
			outlineStyle: computed.outlineStyle,
			outlineWidth: computed.outlineWidth,
			outlineColor: computed.outlineColor,
			labelSize: getComputedStyle(
				document.querySelector('label[for="link"]') as Element,
			).fontSize,
			border: computed.borderTopColor,
			background: getComputedStyle(el.closest('.card') as Element)
				.backgroundColor,
		}
	})
	expect(style.fontSize).toBe('16px')
	expect(Number.parseFloat(style.labelSize)).toBeGreaterThanOrEqual(14)
	expect(style.outlineStyle).not.toBe('none')
	expect(Number.parseFloat(style.outlineWidth)).toBeGreaterThanOrEqual(2)
	// The ring is a control boundary: it clears 3:1 against the surface it
	// sits on, the same bar as the field border (WCAG 2.4.13, 1.4.11).
	expect(
		await computedContrast(page, style.outlineColor, style.background),
		'focus ring against the card surface',
	).toBeGreaterThanOrEqual(3)
	expect(
		await computedContrast(page, style.border, style.background),
	).toBeGreaterThanOrEqual(3)
})

test('brand-coloured words read at 4.5:1 on every surface in every preset', async ({
	browser,
	baseURL,
	csp,
}) => {
	test.skip(
		test.info().project.name !== 'chromium',
		'colours do not depend on the viewport',
	)
	for (const colorScheme of ['light', 'dark'] as const) {
		for (const [preset, seed] of Object.entries(BRAND_PRESET_SEEDS)) {
			for (const style of ['neutral', 'material']) {
				const context = await csp.context(browser, { colorScheme, baseURL })
				await context.addInitScript(
					(choice) => localStorage.setItem('sealbox.theme', choice),
					JSON.stringify({ seed, mode: 'system', style }),
				)
				const page = await context.newPage()
				await page.goto('/')
				await applied(page)
				const colours = await page.evaluate(() => {
					const probe = document.body.appendChild(document.createElement('i'))
					const resolve = (value: string) => {
						probe.style.color = value
						return getComputedStyle(probe).color
					}
					return {
						text: resolve('var(--brand-text)'),
						surfaces: [
							'var(--bg)',
							'var(--surface)',
							'var(--surface-sunken)',
							// The badge of the manage page.
							'color-mix(in oklch, var(--brand) 10%, var(--surface))',
						].map(resolve),
					}
				})
				for (const surface of colours.surfaces) {
					const ratio = await computedContrast(page, colours.text, surface)
					expect(
						ratio,
						`${colorScheme} ${preset} ${style}: ${colours.text} on ${surface} is ${ratio.toFixed(2)}:1`,
					).toBeGreaterThanOrEqual(4.5)
				}
				await context.close()
			}
		}
	}
})

test('links use the readable brand colour', async ({ page }) => {
	await page.goto('/')
	const [link, token] = await page.evaluate(() => {
		const a = document.createElement('a')
		a.href = '#'
		const probe = document.createElement('i')
		probe.style.color = 'var(--brand-text)'
		document.body.append(a, probe)
		return [getComputedStyle(a).color, getComputedStyle(probe).color]
	})
	expect(link).toBe(token)
})
