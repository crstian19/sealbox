import { expect, type Page } from '@playwright/test'
import { touchTap } from './touch.ts'

/**
 * chooseViews picks one option of the 'Can be opened' row.
 *
 * The card shows aurora's SegmentedControl (a row of tabs) when it has room
 * for the control's fixed-width tray, and an aurora Select on a phone. Both
 * are driven the way a user would, so one scenario covers either.
 */
export async function chooseViews(page: Page, label: string): Promise<void> {
	const tabs = page.getByRole('tab', { name: label })
	const select = page.getByRole('button', { name: 'Can be opened' })
	await expect(tabs.or(select)).toBeVisible()
	if (await tabs.count()) {
		await touchTap(tabs)
		return
	}
	await touchTap(select)
	await touchTap(page.getByRole('option', { name: label }))
}
