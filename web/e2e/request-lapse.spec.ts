import { expect, test } from './fixtures.ts'
import { touchTap } from './touch.ts'

/** A request reserves 15 minutes before it asks for the expiry (spec §4). */
test('a request that lapsed on the expiry step can still be finished', async ({
	page,
}) => {
	await page.goto('/request')
	await touchTap(page.getByRole('button', { name: 'Create request' }))
	await touchTap(page.getByRole('button', { name: /^Expires after/ }))
	await touchTap(page.getByRole('option', { name: '1 hour' }))
	await expect(page.getByRole('listbox')).toHaveCount(0)
	const puts: { url: string; ttl: number }[] = []
	await page.route(/\/api\/requests\/[^/]+$/, async (route) => {
		const req = route.request()
		if (req.method() !== 'PUT') return route.fallback()
		puts.push({ url: req.url(), ttl: req.postDataJSON().ttl_seconds })
		// The first reservation is older than its 15 minutes.
		if (puts.length === 1) await route.fulfill({ status: 404 })
		else await route.fallback()
	})
	await touchTap(page.getByRole('button', { name: 'Create the links' }))
	await expect(
		page.getByRole('heading', { name: 'Your request links are ready' }),
	).toBeVisible()
	expect(puts).toHaveLength(2)
	expect(puts[1]?.url).not.toBe(puts[0]?.url)
	expect(puts.map((p) => p.ttl)).toEqual([3600, 3600])
	// The links open the new reservation.
	await page.goto(await page.locator('#req-public').inputValue())
	await expect(
		page.getByRole('button', { name: 'Send response' }),
	).toBeVisible()
})
