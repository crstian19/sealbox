import { AxeBuilder } from '@axe-core/playwright'
import { expect, type Page, test } from './fixtures.ts'
import { touchTap } from './touch.ts'

/** modeFor maps the Playwright project to the SEALBOX_INTRO mode it serves:
 * the default instance is short, the two extra instances are full and off. */
function modeFor(project: string): 'full' | 'short' | 'off' {
	if (project === 'intro-full') return 'full'
	if (project === 'intro-off') return 'off'
	return 'short'
}

/** brandNameFor is the instance name the project's server serves. */
function brandNameFor(project: string): string {
	return project === 'chromium' || project === 'mobile'
		? 'Acme Corp'
		: 'sealbox'
}

/** waitForMode waits until /branding.json has arrived and the explainer
 * matches the instance mode (it starts as short before branding loads). */
async function waitForMode(page: Page, mode: string): Promise<void> {
	if (mode === 'off') {
		await expect(page.locator('.intro')).toHaveCount(0)
		return
	}
	await expect(page.locator('.intro')).toBeVisible()
	if (mode === 'full') {
		await expect(page.locator('.intro details')).toHaveCount(5)
	} else {
		await expect(page.locator('.intro details')).toHaveCount(0)
	}
}

test('the create page explains the tool in the configured mode', async ({
	page,
}) => {
	const mode = modeFor(test.info().project.name)
	await page.goto('/')
	await expect(
		page.getByRole('heading', { name: 'Share a secret' }),
	).toBeVisible()
	await waitForMode(page, mode)

	if (mode === 'off') {
		await expect(
			page.getByRole('heading', { name: 'How it works' }),
		).toHaveCount(0)
		return
	}

	await expect(
		page.getByRole('heading', { name: 'How it works' }),
	).toBeVisible()
	const steps = page.locator('.intro .steps li')
	await expect(steps).toHaveCount(3)
	await expect(steps.nth(0)).toHaveText(
		'Paste it. It is encrypted in this browser before it leaves.',
	)
	await expect(steps.nth(1)).toHaveText(
		'Send the link. The key is in the link, so the server never has it.',
	)
	await expect(steps.nth(2)).toHaveText(
		'It is opened, then deleted. Or it expires, whichever comes first.',
	)

	if (mode === 'short') {
		await expect(
			page.getByRole('heading', { name: 'What the server can see' }),
		).toHaveCount(0)
		await expect(page.locator('.intro details')).toHaveCount(0)
		return
	}

	await expect(
		page.getByRole('heading', { name: 'What the server can see' }),
	).toBeVisible()
	await expect(page.locator('.intro .server-lists ul')).toHaveCount(2)
	const summaries = page.locator('.intro details summary')
	await expect(summaries).toHaveCount(5)
	const questions = [
		'What if someone opens the link before the right person?',
		'Can I get it back?',
		'What does the password add?',
		'Can I run it myself?',
		'Can my agents use it?',
	]
	for (const [i, question] of questions.entries()) {
		await expect(summaries.nth(i)).toHaveText(question)
	}
	for (const i of [3, 4]) {
		const link = page.locator('.intro details').nth(i).locator('a')
		await expect(link).toHaveAttribute(
			'href',
			'https://github.com/crstian19/sealbox',
		)
		await expect(link).toContainText('README')
	}
})

test('the explainer stays hidden once a link is created or sign-in replaces the form', async ({
	page,
}) => {
	const mode = modeFor(test.info().project.name)

	await page.goto('/')
	await expect(
		page.getByRole('heading', { name: 'Share a secret' }),
	).toBeVisible()
	await waitForMode(page, mode)

	await page.getByLabel('Secret', { exact: true }).fill('intro visibility')
	await touchTap(page.getByRole('button', { name: 'Create link' }))
	await expect(
		page.getByRole('heading', { name: 'Your link is ready' }),
	).toBeVisible()
	await expect(page.locator('.intro')).toHaveCount(0)

	// Back to the form: the explainer returns.
	await touchTap(page.getByRole('button', { name: 'Share another secret' }))
	await expect(
		page.getByRole('heading', { name: 'Share a secret' }),
	).toBeVisible()
	await waitForMode(page, mode)

	// An auth gate replaces the form with the sign-in card: no explainer.
	await page.route('**/api/v1/me', (route) =>
		route.fulfill({
			json: { authMode: 'oidc', authenticated: false, email: '' },
		}),
	)
	await page.goto('/')
	await expect(
		page.getByRole('heading', { name: 'Sign in to create a secret' }),
	).toBeVisible()
	await expect(page.locator('.intro')).toHaveCount(0)
	await page.unroute('**/api/v1/me')
})

test('the reveal and respond pages explain themselves in every mode', async ({
	page,
}) => {
	const project = test.info().project.name
	const mode = modeFor(project)
	const name = brandNameFor(project)

	await page.goto('/')
	await expect(
		page.getByRole('heading', { name: 'Share a secret' }),
	).toBeVisible()
	await waitForMode(page, mode)

	await page.getByLabel('Secret', { exact: true }).fill('a secret to reveal')
	await touchTap(page.getByRole('button', { name: 'Create link' }))
	await expect(
		page.getByRole('heading', { name: 'Your link is ready' }),
	).toBeVisible()
	const link = await page.locator('#link').inputValue()

	await page.goto(link)
	await expect(
		page.getByRole('heading', { name: 'Someone shared a secret with you' }),
	).toBeVisible()
	const revealLead = page.locator('.card .lead')
	await expect(revealLead).toContainText(
		`Someone sent you a secret through ${name}.`,
	)
	await expect(revealLead).toContainText('opening it uses one view')

	// The respond page, reached through a fresh request.
	await page.goto('/request')
	await touchTap(page.getByRole('button', { name: 'Create request' }))
	await expect(
		page.getByRole('heading', {
			name: 'How long should the request stay open?',
		}),
	).toBeVisible()
	await touchTap(page.getByRole('button', { name: 'Create the links' }))
	await expect(
		page.getByRole('heading', { name: 'Your request links are ready' }),
	).toBeVisible()
	const publicLink = await page.locator('#req-public').inputValue()
	await page.goto(publicLink)
	await expect(
		page.getByRole('heading', { name: 'Someone asked you for a secret' }),
	).toBeVisible()
	const respondLead = page.locator('.card .lead')
	await expect(respondLead).toContainText(`${name} asked you for a secret.`)
	await expect(respondLead).toContainText(
		'only the person who asked can open it',
	)
})

test('the form stays first and the create button stays inside a 1440x900 viewport', async ({
	page,
}) => {
	const mode = modeFor(test.info().project.name)
	await page.setViewportSize({ width: 1440, height: 900 })
	await page.goto('/')
	await expect(
		page.getByRole('heading', { name: 'Share a secret' }),
	).toBeVisible()
	await waitForMode(page, mode)

	const order = await page.evaluate(() => {
		const form = document.querySelector('main form.card')
		const intro = document.querySelector('main .intro')
		if (!form) return 'no form'
		if (!intro) return 'form only'
		return form.compareDocumentPosition(intro) &
			Node.DOCUMENT_POSITION_FOLLOWING
			? 'form first'
			: 'intro first'
	})
	expect(order).toBe(mode === 'off' ? 'form only' : 'form first')

	const box = await page
		.locator('[data-testid="create-submit"] button')
		.first()
		.boundingBox()
	expect(box).not.toBeNull()
	expect(box?.y ?? -1).toBeGreaterThanOrEqual(0)
	expect((box?.y ?? 0) + (box?.height ?? 0)).toBeLessThanOrEqual(900)
})

test('axe finds no violations on the create page in full mode', async ({
	page,
}) => {
	test.skip(
		test.info().project.name !== 'intro-full',
		'only the full instance renders the full explainer',
	)
	await page.goto('/')
	await expect(
		page.getByRole('heading', { name: 'Share a secret' }),
	).toBeVisible()
	await waitForMode(page, 'full')
	const violations = (
		await new AxeBuilder({ page }).disableRules('color-contrast').analyze()
	).violations
	expect(violations).toEqual([])
})
