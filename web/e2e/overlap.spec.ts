import { expect, type Page, test } from './fixtures.ts'
import { touchTap } from './touch.ts'

// Nothing may cover a control: an open list paints over whatever follows it
// on the page, and at rest no two controls share space.

const WIDTHS = [320, 390, 768, 1175]

test.beforeEach(() => {
	test.skip(
		test.info().project.name !== 'chromium',
		'the walk sets its own widths',
	)
})

/** settle waits until every finite animation is done and no control or option
 * moves any more: aurora springs its lists from script, which getAnimations
 * does not report. */
async function settle(page: Page): Promise<void> {
	await page.evaluate(async () => {
		const finite = document
			.getAnimations()
			.filter((a) =>
				Number.isFinite(Number(a.effect?.getComputedTiming().endTime)),
			)
		await Promise.all(finite.map((a) => a.finished.catch(() => undefined)))
		const boxes = () =>
			[...document.querySelectorAll('button, input, [role="option"]')]
				.map((el) => {
					const r = el.getBoundingClientRect()
					return [r.x, r.y, r.width, r.height].map(Math.round).join()
				})
				.join(' ')
		let last = boxes()
		for (let still = 0; still < 15; ) {
			await new Promise(requestAnimationFrame)
			const now = boxes()
			still = now === last ? still + 1 : 0
			last = now
		}
	})
}

/** coveredOptions names every option of the open list with a point that
 * belongs to something else, which is what the user would see and press. */
function coveredOptions(page: Page): Promise<string[]> {
	return page.getByRole('listbox').evaluate((list) => {
		const covered: string[] = []
		for (const option of list.querySelectorAll('[role="option"]')) {
			const r = option.getBoundingClientRect()
			const xs = [r.left + 4, r.left + r.width / 2, r.right - 4]
			const ys = [r.top + 4, r.top + r.height / 2, r.bottom - 4]
			for (const x of xs) {
				for (const y of ys) {
					const hit = document.elementFromPoint(x, y)
					if (hit && list.contains(hit)) continue
					covered.push(
						`"${option.textContent?.trim()}" under <${hit?.tagName.toLowerCase()} class="${hit?.className}"> ${hit?.textContent?.trim().slice(0, 30)}`,
					)
				}
			}
		}
		return [...new Set(covered)]
	})
}

/** checkLists opens every list on the page, one at a time. */
async function checkLists(page: Page, where: string): Promise<void> {
	const triggers = page.locator('button[aria-haspopup="listbox"]:visible')
	const count = await triggers.count()
	expect(count, `${where} has a list to open`).toBeGreaterThan(0)
	for (let i = 0; i < count; i++) {
		const trigger = triggers.nth(i)
		const name = await trigger.getAttribute('aria-label')
		await settle(page)
		await touchTap(trigger)
		await expect(page.getByRole('listbox')).toBeVisible()
		await settle(page)
		expect(
			await coveredOptions(page),
			`${where}: nothing covers the open list "${name}"`,
		).toEqual([])
		await page.keyboard.press('Escape')
		await expect(page.getByRole('listbox')).toHaveCount(0)
	}
}

/** checkControls asserts that no two controls at rest share space. */
async function checkControls(page: Page, where: string): Promise<void> {
	await settle(page)
	const clashes = await page.evaluate(() => {
		const controls = [
			...document.querySelectorAll<HTMLElement>(
				'button, a[href], input, select, textarea, summary',
			),
		].filter(
			(el) =>
				el.checkVisibility({
					opacityProperty: true,
					visibilityProperty: true,
				}) &&
				el.getBoundingClientRect().width > 1 &&
				!el.closest('.sr-only, [aria-hidden="true"], [inert]'),
		)
		const found: string[] = []
		const name = (el: HTMLElement) =>
			`${el.tagName.toLowerCase()} "${(el.getAttribute('aria-label') ?? el.textContent ?? el.id).trim().slice(0, 30)}"`
		controls.forEach((a, i) => {
			const ra = a.getBoundingClientRect()
			for (const b of controls.slice(i + 1)) {
				if (a.contains(b) || b.contains(a)) continue
				const rb = b.getBoundingClientRect()
				const w = Math.min(ra.right, rb.right) - Math.max(ra.left, rb.left)
				const h = Math.min(ra.bottom, rb.bottom) - Math.max(ra.top, rb.top)
				if (w > 1 && h > 1) found.push(`${name(a)} and ${name(b)}`)
			}
		})
		return found
	})
	expect(clashes, `${where}: controls that share space`).toEqual([])
}

for (const width of WIDTHS) {
	test(`no control is covered at ${width}px`, async ({ page }) => {
		// Every list on five layouts of the form.
		test.setTimeout(90_000)
		// Tall enough to hold every page, so each option can be hit-tested.
		await page.setViewportSize({ width, height: 1800 })
		await page.goto('/')
		await expect(
			page.getByRole('heading', { name: 'Share a secret' }),
		).toBeVisible()
		await checkControls(page, 'create')
		await checkLists(page, 'create')

		// Each kind of generated value shows its own controls.
		for (const kind of ['Passphrase', 'API key']) {
			await touchTap(page.getByRole('button', { name: /^Value type/ }))
			await touchTap(page.getByRole('option', { name: kind }))
			await expect(page.getByRole('listbox')).toHaveCount(0)
			await checkControls(page, `create, ${kind}`)
			await checkLists(page, `create, ${kind}`)
		}

		await touchTap(page.locator('.password-toggle input'))
		await expect(page.getByLabel('Password', { exact: true })).toBeVisible()
		await checkControls(page, 'create, password open')
		await checkLists(page, 'create, password open')

		await page.goto('/request')
		await checkControls(page, 'request')
		await touchTap(page.getByRole('button', { name: 'Create request' }))
		await expect(
			page.getByRole('heading', {
				name: 'How long should the request stay open?',
			}),
		).toBeVisible()
		await checkControls(page, 'request expiry')
		await checkLists(page, 'request expiry')
	})
}
