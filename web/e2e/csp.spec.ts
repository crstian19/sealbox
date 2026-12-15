import { expect, test } from './fixtures.ts'

/**
 * The Trusted Types half of the CSP travels as a header on the shell
 * (web/embed.go), and ./fixtures.ts already fails any test that records a
 * violation. This file pins the other direction: without the header the
 * browser enforces nothing, so a stale binary would turn the whole guard off
 * and every other test would still pass.
 */
const TRUSTED_TYPES =
	"require-trusted-types-for 'script'; trusted-types svelte-trusted-html"

test('the shell answers with the Trusted Types policy', async ({ page }) => {
	const response = await page.goto('/')
	expect(response?.headers()['content-security-policy']).toBe(TRUSTED_TYPES)

	// A client route is the same document, so it carries the same header.
	const route = await page.goto('/request')
	expect(route?.headers()['content-security-policy']).toBe(TRUSTED_TYPES)
})

test('the shell allows inline style attributes but not inline style elements', async ({
	page,
}) => {
	await page.goto('/')
	const csp = await page
		.locator('meta[http-equiv="content-security-policy"]')
		.getAttribute('content')
	expect(csp).toContain("style-src 'self'")
	expect(csp).toContain("style-src-attr 'unsafe-inline'")
	// The blanket fallback would let a script inject a <style> element.
	expect(csp).not.toMatch(/(^|; )style-src [^;]*'unsafe-inline'/)
})

test('the icon SVG carries the sandbox CSP', async ({ request }) => {
	const svg = await request.get('/favicon.svg')
	expect(svg.ok()).toBe(true)
	const csp = svg.headers()['content-security-policy'] ?? ''
	expect(csp).toContain("default-src 'none'")
	expect(csp).toContain('sandbox')
})

test('assets and the API do not carry the policy', async ({ request }) => {
	const asset = await request.get('/favicon.png')
	expect(asset.ok()).toBe(true)
	expect(asset.headers()['content-security-policy']).toBeUndefined()

	const api = await request.get('/api/openapi.json')
	expect(api.ok()).toBe(true)
	expect(api.headers()['content-security-policy']).toBeUndefined()
})
