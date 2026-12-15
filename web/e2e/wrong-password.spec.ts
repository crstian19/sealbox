import { expect, test } from './fixtures.ts'
import { createSecret } from './forms.ts'
import { touchTap } from './touch.ts'

/**
 * A wrong password and a spent secret answer with the same 404 (spec §5). The
 * page tells them apart with the metadata, which opens with the key alone.
 */

test('a right password is not called wrong once the secret is gone', async ({
	page,
	browser,
	csp,
}) => {
	test.slow()
	const { link } = await createSecret(page, 'one of us', { password: 'right' })
	const other = await (await csp.context(browser)).newPage()
	for (const p of [page, other]) {
		await p.goto(link)
		await p.getByLabel('Password', { exact: true }).fill('right')
	}
	await touchTap(other.getByRole('button', { name: 'Reveal secret' }))
	await expect(other.locator('.secret-box .real')).toHaveText('one of us')
	await other.context().close()

	await touchTap(page.getByRole('button', { name: 'Reveal secret' }))
	await expect(
		page.getByRole('heading', { name: 'This secret is not available' }),
	).toBeVisible()
})

test('a wrong password is still called wrong', async ({ page }) => {
	const { link } = await createSecret(page, 'still here', {
		password: 'right',
	})
	await page.goto(link)
	await page.getByLabel('Password', { exact: true }).fill('wrong')
	await touchTap(page.getByRole('button', { name: 'Reveal secret' }))
	await expect(page.getByText('That password did not work')).toBeVisible()
})
