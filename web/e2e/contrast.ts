import type { Page } from './fixtures.ts'

/** computedContrast reads two computed colours through a canvas and returns their
 * WCAG ratio, so oklch() and rgb() serialise the same way. */
export async function computedContrast(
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
