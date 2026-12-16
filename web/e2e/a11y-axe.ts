import { AxeBuilder } from '@axe-core/playwright'
import type { Result } from 'axe-core'
import { computedContrast } from './contrast.ts'
import type { Page } from './fixtures.ts'
import { expect, test } from './fixtures.ts'

/** effectiveColors reads the computed text colour and the solid background
 * behind an element, compositing translucent layers up to the first opaque
 * one. Axe leaves these nodes incomplete when a pseudo element or gradient
 * sits in the background, so their ratio is measured here instead. */
async function effectiveColors(
	page: Page,
	selector: string,
): Promise<{
	fg: string
	bg: string
	fontSize: string
	fontWeight: string
	text: string
} | null> {
	return page.evaluate((sel) => {
		const el = document.querySelector(sel)
		if (!el) return null
		const canvas = document.createElement('canvas')
		canvas.width = 1
		canvas.height = 1
		const ctx = canvas.getContext('2d')
		if (!ctx) throw new Error('no 2d canvas')
		const parse = (css: string) => {
			ctx.clearRect(0, 0, 1, 1)
			ctx.fillStyle = '#000000'
			ctx.fillStyle = css
			ctx.fillRect(0, 0, 1, 1)
			const [r, g, b, a] = ctx.getImageData(0, 0, 1, 1).data
			return { r: r ?? 0, g: g ?? 0, b: b ?? 0, a: (a ?? 255) / 255 }
		}
		const over = (
			top: { r: number; g: number; b: number; a: number },
			bottom: { r: number; g: number; b: number; a: number },
		) => ({
			r: top.r * top.a + bottom.r * (1 - top.a),
			g: top.g * top.a + bottom.g * (1 - top.a),
			b: top.b * top.a + bottom.b * (1 - top.a),
			a: top.a + bottom.a * (1 - top.a),
		})
		const layers: { r: number; g: number; b: number; a: number }[] = []
		let node: Element | null = el
		while (node) {
			// A chosen segmented-control option paints its pill on a sibling
			// indicator, not on the button itself.
			if (
				node instanceof HTMLElement &&
				node.classList.contains('seg') &&
				node.classList.contains('on')
			) {
				const ind = node.parentElement?.querySelector<HTMLElement>('.ind')
				if (ind) {
					const layer = parse(getComputedStyle(ind).backgroundColor)
					if (layer.a > 0) {
						layers.push(layer)
						if (layer.a >= 0.999) break
					}
				}
			}
			const layer = parse(getComputedStyle(node).backgroundColor)
			if (layer.a > 0) layers.push(layer)
			if (layer.a >= 0.999) break
			node = node.parentElement
		}
		let base = { r: 255, g: 255, b: 255, a: 1 }
		for (const layer of layers.reverse()) base = over(layer, base)
		const style = getComputedStyle(el)
		return {
			fg: style.color,
			bg: `rgb(${Math.round(base.r)}, ${Math.round(base.g)}, ${Math.round(base.b)})`,
			fontSize: style.fontSize,
			fontWeight: style.fontWeight,
			text: (el.textContent ?? '').replace(/\s+/g, ' ').trim().slice(0, 48),
		}
	}, selector)
}

/** checkIncompleteContrast measures every node axe left incomplete for
 * colour contrast with computedContrast. */
async function checkIncompleteContrast(
	page: Page,
	where: string,
	incomplete: Result[],
): Promise<void> {
	for (const item of incomplete) {
		if (item.id !== 'color-contrast') continue
		for (const node of item.nodes) {
			const selector = String(node.target[node.target.length - 1] ?? '')
			const colors = await effectiveColors(page, selector)
			expect(colors, `${where}: ${selector} exists`).not.toBeNull()
			if (!colors) continue
			const ratio = await computedContrast(page, colors.fg, colors.bg)
			const wanted = Number.parseFloat(
				String(node.any[0]?.data?.expectedContrastRatio ?? '4.5'),
			)
			expect(
				ratio,
				`${where}: "${colors.text}" ${colors.fg} on ${colors.bg} is ${ratio.toFixed(2)}:1, needs ${wanted}:1`,
			).toBeGreaterThanOrEqual(wanted)
		}
	}
}

/**
 * axeScan runs axe with every rule on and fails on any violation. A violation
 * that comes only from aurora-ui is listed in auroraIds and the test is
 * skipped with that rule id, so it stays visible in the report.
 */
export async function axeScan(
	page: Page,
	where: string,
	auroraIds: string[] = [],
): Promise<void> {
	const results = await new AxeBuilder({ page }).analyze()
	await checkIncompleteContrast(page, where, results.incomplete)
	const unknown = results.violations.filter((v) => !auroraIds.includes(v.id))
	expect(
		unknown.map((v) => ({
			id: v.id,
			nodes: v.nodes.map((n) => ({ target: n.target, html: n.html })),
		})),
		`${where}: axe violations`,
	).toEqual([])
	const known = results.violations.filter((v) => auroraIds.includes(v.id))
	if (known.length > 0) {
		const ids = [...new Set(known.map((v) => v.id))].sort().join(', ')
		test.skip(true, `${where}: axe ${ids} is caused inside aurora-ui`)
	}
}
