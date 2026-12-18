// Runtime branding metadata, loaded from /branding.json at app startup.
// Falls back to defaults when the server is unreachable.

import { applyDefaultLang, isLang } from './i18n.svelte'
import { type IntroMode, parseIntro } from './intro.ts'
import { type BrandPreset, parseBrandPreset } from './theme/presets'
import { parseThemeStyle, type ThemeStyle } from './theme/styles'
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
	/** themeStyle is the instance default style (SEALBOX_THEME_STYLE):
	 * neutral or material. It is the default until a person picks another. */
	themeStyle: ThemeStyle
	/** intro is how much the create page explains below the form
	 * (SEALBOX_INTRO): full, short or off. */
	intro: IntroMode
}

/** DEFAULT_BRAND_NAME is the name an instance has with no branding
 * configured. The header shows the sealbox lockup for it, because the artwork
 * already carries the wordmark. */
export const DEFAULT_BRAND_NAME = 'sealbox'

/**
 * parseFooterLinks keeps only entries whose label is a non-empty string and
 * whose url is an absolute http(s) URL. The layout binds url straight into an
 * href, so an entry carrying another scheme (javascript:, data:, …) must never
 * reach the DOM — footer links point at the operator's own sites, so unlike a
 * manage link they are not origin-restricted, only scheme-restricted.
 */
export function parseFooterLinks(
	raw: unknown,
): { label: string; url: string }[] {
	if (!Array.isArray(raw)) return []
	const links: { label: string; url: string }[] = []
	for (const entry of raw) {
		if (typeof entry !== 'object' || entry === null) continue
		const { label, url } = entry as { label?: unknown; url?: unknown }
		if (typeof label !== 'string' || !label) continue
		if (typeof url !== 'string') continue
		let parsed: URL
		try {
			parsed = new URL(url)
		} catch {
			continue
		}
		if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') continue
		links.push({ label, url })
	}
	return links
}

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
	themeStyle: 'neutral',
	intro: 'short',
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
		brandingData.footerLinks = parseFooterLinks(data.footerLinks)
		brandingData.brandPreset = parseBrandPreset(data.brandPreset)
		brandingData.hasBrandCSS = Boolean(data.hasBrandCSS)
		brandingData.themePicker = data.themePicker !== false
		brandingData.themeStyle = parseThemeStyle(data.themeStyle)
		brandingData.intro = parseIntro(data.intro)
		applyInstanceBranding({
			preset: brandingData.brandPreset,
			hasBrandCSS: brandingData.hasBrandCSS,
			themePicker: brandingData.themePicker,
			themeStyle: brandingData.themeStyle,
		})
	} catch {
		// Network error — keep defaults; the SPA still renders fine.
	}
}
