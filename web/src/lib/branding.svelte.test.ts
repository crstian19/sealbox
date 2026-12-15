import { describe, expect, it } from 'vitest'
import { brandingData, DEFAULT_BRAND_NAME } from './branding.svelte.js'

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
