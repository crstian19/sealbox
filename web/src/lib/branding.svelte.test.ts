import { describe, expect, it } from 'vite-plus/test'
import {
	brandingData,
	DEFAULT_BRAND_NAME,
	parseFooterLinks,
} from './branding.svelte.js'

describe('branding', () => {
	it('exports defaults', () => {
		expect(brandingData.name).toBe(DEFAULT_BRAND_NAME)
		expect(DEFAULT_BRAND_NAME).toBe('sealbox')
		expect(brandingData.defaultLang).toBe('en')
		expect(brandingData.hasLogo).toBe(false)
		expect(brandingData.hasFavicon).toBe(false)
		expect(brandingData.footerLinks).toEqual([])
		expect(brandingData.brandPreset).toBe('terminal')
		expect(brandingData.hasBrandCSS).toBe(false)
		expect(brandingData.themePicker).toBe(true)
		expect(brandingData.intro).toBe('short')
	})

	it('name is always a non-empty string', () => {
		expect(typeof brandingData.name).toBe('string')
		expect(brandingData.name.length).toBeGreaterThan(0)
	})
})

describe('parseFooterLinks', () => {
	it('keeps absolute http(s) links', () => {
		const links = [
			{ label: 'Docs', url: 'https://example.com/docs' },
			{ label: 'Status', url: 'http://status.example.com' },
		]
		expect(parseFooterLinks(links)).toEqual(links)
	})

	it('drops dangerous url schemes before they reach an href', () => {
		for (const url of [
			'javascript:alert(document.cookie)',
			'JavaScript:alert(1)',
			'data:text/html,<script>alert(1)</script>',
			'vbscript:msgbox(1)',
			'/relative/path',
			'not a url',
		]) {
			expect(parseFooterLinks([{ label: 'x', url }])).toEqual([])
		}
	})

	it('drops entries with a missing or non-string label or url', () => {
		expect(
			parseFooterLinks([
				{ label: '', url: 'https://example.com' },
				{ label: 'No url' },
				{ label: 42, url: 'https://example.com' },
				{ url: 'https://example.com' },
				'https://example.com',
				null,
			]),
		).toEqual([])
	})

	it('returns an empty array for a non-array input', () => {
		expect(parseFooterLinks(undefined)).toEqual([])
		expect(parseFooterLinks(null)).toEqual([])
		expect(parseFooterLinks('https://example.com')).toEqual([])
	})

	it('keeps the valid entries and drops the invalid ones in a mixed list', () => {
		const good = { label: 'Docs', url: 'https://example.com/docs' }
		expect(
			parseFooterLinks([good, { label: 'Evil', url: 'javascript:alert(1)' }]),
		).toEqual([good])
	})
})
