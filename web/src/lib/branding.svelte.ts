// Runtime branding metadata, loaded from /branding.json at app startup.
// Falls back to defaults when the server is unreachable.

import { applyDefaultLang, isLang } from './i18n.svelte'
import { type BrandPreset, parseBrandPreset } from './theme/presets'
import { applyInstanceBranding } from './theme/theme.svelte'

export interface BrandConfig {
	name: string
	defaultLang: string
	hasLogo: boolean
	hasFavicon: boolean
	footerLinks: { label: string; url: string }[]
	/** brandPreset is the instance default sealbox preset: terminal, lacre or
	 * ciruela. The picker still offers the other presets unless disabled. */
	brandPreset: BrandPreset
	/** hasBrandCSS is true when the operator mounted SEALBOX_BRAND_CSS: the
	 * stylesheet's --brand is then the default seed instead of the preset. */
	hasBrandCSS: boolean
	/** themePicker is false when the operator fixed the palette to the brand
	 * colour (SEALBOX_THEME_PICKER=false): the header shows no picker. */
	themePicker: boolean
}

/** DEFAULT_BRAND_NAME is the name an instance has with no branding
 * configured. The header shows the sealbox lockup for it, because the artwork
 * already carries the wordmark. */
export const DEFAULT_BRAND_NAME = 'sealbox'

// Exported directly: $state allows mutating properties but not reassigning
// the whole object when exported. The layout reads from this object.
export const brandingData = $state<BrandConfig>({
	name: DEFAULT_BRAND_NAME,
	defaultLang: 'en',
	hasLogo: false,
	hasFavicon: false,
	footerLinks: [],
	brandPreset: 'terminal',
	hasBrandCSS: false,
	themePicker: true,
})

/** Fetch /branding.json and update brandingData. Fire-and-forget. */
export async function loadBranding(): Promise<void> {
	try {
		const res = await fetch('/branding.json', { cache: 'no-store' })
		if (!res.ok) return
		const data = await res.json()
		if (typeof data !== 'object' || data === null) return
		if (typeof data.name === 'string' && data.name)
			brandingData.name = data.name
		if (typeof data.defaultLang === 'string' && isLang(data.defaultLang)) {
			brandingData.defaultLang = data.defaultLang
			applyDefaultLang(data.defaultLang)
		}
		brandingData.hasLogo = Boolean(data.hasLogo)
		brandingData.hasFavicon = Boolean(data.hasFavicon)
		if (Array.isArray(data.footerLinks))
			brandingData.footerLinks = data.footerLinks
		brandingData.brandPreset = parseBrandPreset(data.brandPreset)
		brandingData.hasBrandCSS = Boolean(data.hasBrandCSS)
		brandingData.themePicker = data.themePicker !== false
		applyInstanceBranding({
			preset: brandingData.brandPreset,
			hasBrandCSS: brandingData.hasBrandCSS,
			themePicker: brandingData.themePicker,
		})
	} catch {
		// Network error — keep defaults; the SPA still renders fine.
	}
}
