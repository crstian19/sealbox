import { expect, type Page } from '@playwright/test'
import { touchTap } from './touch.ts'

/**
 * chooseViews picks one option of the 'Can be opened' row.
 *
 * The card shows aurora's SegmentedControl (a radio group) when it has room
 * for the control's fixed-width tray, and an aurora Select on a phone. Both
 * are driven the way a user would, so one scenario covers either. The choice
 * is checked before returning: a tap that missed would otherwise only show up
 * as a mystery much later in the scenario.
 */
export async function chooseViews(page: Page, label: string): Promise<void> {
	const radios = page.getByRole('radio', { name: label })
	// The Select's accessible name carries the visible value too ("Can be
	// opened: 1 time", WCAG 2.5.3), so match the label as a prefix.
	const select = page.getByRole('button', { name: /^Can be opened/ })
	await expect(radios.or(select)).toBeVisible()
	if (await radios.count()) {
		await touchTap(radios)
		await expect(radios).toHaveAttribute('aria-checked', 'true')
		return
	}
	await touchTap(select)
	await touchTap(page.getByRole('option', { name: label }))
	await expect(select).toContainText(label)
	// The list fades out for a moment after the choice and its rows still
	// swallow taps until it goes: wait for it before the next step.
	await expect(page.getByRole('listbox')).toHaveCount(0)
}
