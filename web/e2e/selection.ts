import type { Page } from '@playwright/test'

/**
 * Driving text selection like a person does, so a rule that widens the
 * selection to a whole block (user-select: all) shows up as the plain
 * difference it is: the characters taken, not the CSS behind them.
 */

/** Rect is the box of a run of characters on screen, in CSS pixels. */
export type Rect = { x: number; y: number; width: number; height: number }

/** textRect returns the box of the characters [from, to) of the text inside
 * `selector`'s first text node, or null when the element is not there.
 *
 * The range is only measured, never added to the selection: the selection
 * stays whatever the person last did. */
export function textRect(
	page: Page,
	selector: string,
	from: number,
	to: number,
): Promise<Rect | null> {
	return page.evaluate(
		([selector, from, to]) => {
			const node = document.querySelector(selector)?.firstChild
			if (!(node instanceof Text)) return null
			const range = document.createRange()
			range.setStart(node, from)
			range.setEnd(node, to)
			const box = range.getBoundingClientRect()
			return { x: box.x, y: box.y, width: box.width, height: box.height }
		},
		[selector, from, to] as [string, number, number],
	)
}

/** selectedText is the text a person would copy right now. */
export function selectedText(page: Page): Promise<string> {
	return page.evaluate(() => window.getSelection()?.toString() ?? '')
}

/** clearSelection drops whatever was selected, so the next gesture starts clean. */
export async function clearSelection(page: Page): Promise<void> {
	await page.evaluate(() => window.getSelection()?.removeAllRanges())
}

/** selectText double-clicks the characters [from, from + length) of the text
 * inside `selector`: the gesture that takes one word on its own. */
export async function doubleClickText(
	page: Page,
	selector: string,
	from: number,
	length: number,
): Promise<void> {
	const box = await textRect(page, selector, from, from + length)
	if (!box) throw new Error(`doubleClickText: no text in ${selector}`)
	await page.mouse.dblclick(box.x + box.width / 2, box.y + box.height / 2)
}

/** dragText presses on the first character of [from, from + length) and
 * releases over its last one: the gesture that takes a run of characters. */
export async function dragText(
	page: Page,
	selector: string,
	from: number,
	length: number,
): Promise<void> {
	const start = await textRect(page, selector, from, from + 1)
	const end = await textRect(page, selector, from + length - 1, from + length)
	if (!start || !end) throw new Error(`dragText: no text in ${selector}`)
	// The caret follows the nearest character edge, so press just inside the
	// first one and release just inside the far side of the last one.
	const x1 = start.x + 1
	const y1 = start.y + start.height / 2
	const x2 = end.x + end.width - 1
	const y2 = end.y + end.height / 2
	await page.mouse.move(x1, y1)
	await page.mouse.down()
	// Several moves: one jump can land as a click without a drag.
	await page.mouse.move(x2, y2, { steps: 8 })
	await page.mouse.up()
}
