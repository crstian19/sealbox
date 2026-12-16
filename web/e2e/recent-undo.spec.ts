import { expect, type Page, test } from './fixtures.ts'
import { touchTap } from './touch.ts'

/**
 * Undo for the recent list: clearing or removing forgets storage at once,
 * says what happened and offers one step back, merging with what storage holds
 * when the key is pressed.
 */

const id = (n: number): string => n.toString(36).padStart(22, '0')
const token = (n: number): string =>
	'A'.repeat(42) + ('AEIMQUYcgkosw048'[n % 16] ?? 'A')

function row(
	n: number,
	created: number,
	{
		views = 1,
		expires = Date.UTC(2027, 0, 1),
	}: { views?: number; expires?: number } = {},
) {
	return {
		created_at: new Date(created).toISOString(),
		expires_at: new Date(expires).toISOString(),
		views,
		manage_link: `/s/${id(n)}/manage#1.${token(n)}`,
	}
}

async function seed(page: Page, rows: ReturnType<typeof row>[]): Promise<void> {
	await page.goto('/')
	await page.evaluate(
		(entries) =>
			localStorage.setItem('sealbox.recent', JSON.stringify(entries)),
		rows,
	)
	await page.goto('/recent')
	await expect(
		page.getByRole('heading', { name: 'Recent links on this device' }),
	).toBeVisible()
}

function storedLinks(page: Page): Promise<string> {
	return page.evaluate(() => localStorage.getItem('sealbox.recent') ?? '')
}

function activeId(page: Page): Promise<string> {
	return page.evaluate(() => document.activeElement?.id ?? '')
}

test('clearing says so, clears storage at once, and Undo restores the order', async ({
	page,
}) => {
	const rows = [
		row(1, Date.UTC(2026, 3, 1)),
		row(2, Date.UTC(2026, 3, 2)),
		row(3, Date.UTC(2026, 3, 3)),
	]
	await seed(page, rows)
	const links = page.locator('li.row a.cta')
	await expect(links).toHaveCount(3)
	const order = await links.evaluateAll((els) =>
		els.map((el) => el.getAttribute('href')),
	)
	expect(order).toEqual([
		rows[2]?.manage_link,
		rows[1]?.manage_link,
		rows[0]?.manage_link,
	])

	await touchTap(page.getByRole('button', { name: 'Clear the list' }))
	await expect(page.getByRole('button', { name: 'Undo' })).toBeVisible()
	await expect(page.locator('.undo-bar p')).toHaveText('The list was cleared.')
	await expect(
		page.getByText('No links saved on this device yet.'),
	).toBeVisible()
	await expect(page.locator('p[role="status"]')).toContainText(
		'The list was cleared.',
	)
	// Storage is already gone before Undo is pressed.
	expect(await storedLinks(page)).toBe('')
	expect(await activeId(page)).toBe('recent-title')

	await touchTap(page.getByRole('button', { name: 'Undo' }))
	await expect(page.locator('li.row')).toHaveCount(3)
	await expect(page.getByRole('button', { name: 'Undo' })).toHaveCount(0)
	await expect(page.locator('p[role="status"]')).toContainText(
		'The list was restored.',
	)
	expect(
		await page
			.locator('li.row a.cta')
			.evaluateAll((els) => els.map((el) => el.getAttribute('href'))),
	).toEqual(order)
	expect(
		(JSON.parse(await storedLinks(page)) as { manage_link: string }[]).map(
			(e) => e.manage_link,
		),
	).toEqual(order)
	expect(await activeId(page)).toBe('recent-title')
})

test('removing one row can be undone and merges with another tab changes', async ({
	page,
}) => {
	const rows = [
		row(1, Date.UTC(2026, 3, 1)),
		row(2, Date.UTC(2026, 3, 2)),
		row(3, Date.UTC(2026, 3, 3)),
	]
	await seed(page, rows)
	const removes = page.getByRole('button', {
		name: /^Remove link \d+, created/,
	})
	await expect(removes).toHaveCount(3)
	// The second row is the one created in the middle.
	await touchTap(removes.nth(1))
	await expect(removes).toHaveCount(2)
	await expect(page.locator('.undo-bar p')).toHaveText('The link was removed.')
	await expect(page.getByRole('button', { name: 'Undo' })).toBeVisible()

	// Another tab adds a newer row and already has the removed row again.
	const added = row(4, Date.UTC(2026, 3, 4))
	const duplicate = { ...rows[1], views: 5 } as ReturnType<typeof row>
	await page.evaluate(
		(entries) =>
			localStorage.setItem('sealbox.recent', JSON.stringify(entries)),
		[added, duplicate, rows[2], rows[0]],
	)
	await touchTap(page.getByRole('button', { name: 'Undo' }))
	await expect(page.locator('li.row')).toHaveCount(4)
	const stored = JSON.parse(await storedLinks(page)) as {
		manage_link: string
		views: number
	}[]
	expect(stored.map((e) => e.manage_link)).toEqual([
		added.manage_link,
		rows[2]?.manage_link,
		rows[1]?.manage_link,
		rows[0]?.manage_link,
	])
	expect(new Set(stored.map((e) => e.manage_link)).size).toBe(4)
	expect(
		stored.find((e) => e.manage_link === rows[1]?.manage_link)?.views,
	).toBe(5)
})

test('only the last removal can be undone', async ({ page }) => {
	const rows = [row(1, Date.UTC(2026, 3, 1)), row(2, Date.UTC(2026, 3, 2))]
	await seed(page, rows)
	const removes = page.getByRole('button', {
		name: /^Remove link \d+, created/,
	})
	await touchTap(removes.first())
	await expect(page.locator('li.row')).toHaveCount(1)
	await touchTap(
		page.getByRole('button', { name: /^Remove link \d+, created/ }),
	)
	await expect(page.locator('li.row')).toHaveCount(0)
	await expect(page.getByRole('button', { name: 'Undo' })).toBeVisible()
	await touchTap(page.getByRole('button', { name: 'Undo' }))
	await expect(page.locator('li.row')).toHaveCount(1)
	expect(
		(JSON.parse(await storedLinks(page)) as { manage_link: string }[]).map(
			(e) => e.manage_link,
		),
	).toEqual([rows[0]?.manage_link])
})

test('a row the server reports as expired is dropped and is not undoable', async ({
	page,
}) => {
	const expired = row(1, Date.UTC(2026, 3, 1))
	await page.route(/\/api\/secrets\/[^/]+\/status$/, (route) =>
		route.fulfill({
			status: 200,
			json: {
				state: 'expired',
				views_left: 0,
				views_total: 1,
				created_at: expired.created_at,
				expires_at: expired.expires_at,
			},
		}),
	)
	await seed(page, [expired])
	await expect(page.locator('li.row')).toHaveCount(0)
	await expect(
		page.getByText('No links saved on this device yet.'),
	).toBeVisible()
	await expect(page.getByRole('button', { name: 'Undo' })).toHaveCount(0)
	expect(await storedLinks(page)).toBe('')
})

test('Undo is gone after a reload or after leaving the page', async ({
	page,
}) => {
	const rows = [row(1, Date.UTC(2026, 3, 1)), row(2, Date.UTC(2026, 3, 2))]
	await seed(page, rows)
	await touchTap(
		page.getByRole('button', { name: /^Remove link \d+, created/ }).first(),
	)
	await expect(page.getByRole('button', { name: 'Undo' })).toBeVisible()
	await page.reload()
	await expect(page.getByRole('button', { name: 'Undo' })).toHaveCount(0)
	await expect(page.locator('li.row')).toHaveCount(1)

	// Same after leaving the route and coming back.
	await touchTap(
		page.getByRole('button', { name: /^Remove link \d+, created/ }).first(),
	)
	await expect(page.getByRole('button', { name: 'Undo' })).toBeVisible()
	await page.goto('/')
	await page.goto('/recent')
	await expect(page.getByRole('button', { name: 'Undo' })).toHaveCount(0)
	await expect(
		page.getByText('No links saved on this device yet.'),
	).toBeVisible()
})

test('Undo brings back a row another tab added before the list was cleared', async ({
	page,
}) => {
	const shown = row(1, Date.UTC(2026, 3, 1))
	const unseen = row(2, Date.UTC(2026, 3, 2))
	await seed(page, [shown])
	await page.evaluate(
		(entries) =>
			localStorage.setItem('sealbox.recent', JSON.stringify(entries)),
		[unseen, shown],
	)
	await touchTap(page.getByRole('button', { name: 'Clear the list' }))
	await touchTap(page.getByRole('button', { name: 'Undo' }))
	await expect(page.locator('li.row')).toHaveCount(2)
})

test('Undo is in view after removing the first row of a long list', async ({
	page,
}) => {
	await seed(
		page,
		Array.from({ length: 20 }, (_, n) =>
			row(n + 1, Date.UTC(2026, 3, 1) + n * 60_000),
		),
	)
	await touchTap(
		page.getByRole('button', { name: /^Remove link \d+, created/ }).first(),
	)
	await expect(page.getByRole('button', { name: 'Undo' })).toBeInViewport({
		ratio: 1,
	})
})
