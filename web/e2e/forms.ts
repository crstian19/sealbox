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

/** createSecret shares text (and files) and returns every link of the ready
 * card; remember ticks the box that keeps the manage link in this browser. */
export async function createSecret(
	page: Page,
	text: string,
	opts: {
		views?: string
		password?: string
		files?: { name: string; mimeType: string; buffer: Buffer }[]
		remember?: boolean
	} = {},
): Promise<{ link: string; linkNoKey: string; key: string; manage: string }> {
	await page.goto('/')
	await page.getByLabel('Secret', { exact: true }).fill(text)
	if (opts.files) {
		await expect(page.getByRole('button', { name: 'Add files' })).toBeVisible()
		await page.locator('#attach-input').setInputFiles(opts.files)
	}
	if (opts.views) await chooseViews(page, opts.views)
	if (opts.password) {
		await touchTap(page.getByRole('checkbox', { name: 'Password (optional)' }))
		await page.getByLabel('Password', { exact: true }).fill(opts.password)
	}
	await touchTap(page.getByRole('button', { name: 'Create link' }))
	await expect(
		page.getByRole('heading', { name: 'Your link is ready' }),
	).toBeVisible({ timeout: 20000 })
	if (opts.remember) {
		await touchTap(page.getByText('Remember on this device'))
		await expect(
			page.getByText('Adds the manage link to this browser'),
		).toBeVisible()
	}
	return {
		link: await page.locator('#link').inputValue(),
		linkNoKey: await page.locator('#link-no-key').inputValue(),
		key: await page.locator('#key-only').inputValue(),
		manage: await page.locator('#manage').inputValue(),
	}
}

/** createRequest opens a request and returns its two links; ttl picks how long
 * it stays open. */
export async function createRequest(
	page: Page,
	ttl?: string,
): Promise<{ publicLink: string; privateLink: string }> {
	await page.goto('/request')
	await touchTap(page.getByRole('button', { name: 'Create request' }))
	await expect(
		page.getByRole('heading', {
			name: 'How long should the request stay open?',
		}),
	).toBeVisible()
	if (ttl) {
		await touchTap(page.getByRole('button', { name: /^Expires after/ }))
		await touchTap(page.getByRole('option', { name: ttl }))
	}
	await touchTap(page.getByRole('button', { name: 'Create the links' }))
	await expect(
		page.getByRole('heading', { name: 'Your request links are ready' }),
	).toBeVisible()
	return {
		publicLink: await page.locator('#req-public').inputValue(),
		privateLink: await page.locator('#req-private').inputValue(),
	}
}

/** answerRequest sends a text answer through the public link. */
export async function answerRequest(
	page: Page,
	publicLink: string,
	text: string,
): Promise<void> {
	await page.goto(publicLink)
	await page.getByLabel('Secret', { exact: true }).fill(text)
	await touchTap(page.getByRole('button', { name: 'Send response' }))
	await expect(page.getByRole('heading', { name: 'Sent' })).toBeVisible()
}

/** holdToDelete holds Space on the key of the open delete sheet until the page
 * asks the server to delete, however slowly the bar fills on a busy machine. */
export async function holdToDelete(page: Page): Promise<void> {
	await expect(
		page.getByRole('button', { name: /Hold to delete permanently/ }),
	).toBeFocused()
	const asked = page.waitForRequest((r) => r.method() === 'DELETE')
	await page.keyboard.down('Space')
	await asked
	await page.keyboard.up('Space')
}
