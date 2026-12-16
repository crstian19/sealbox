// The theme the person chose: one seed colour (or the instance brand colour)
// plus light, dark or system. The choice lives in localStorage and is painted
// through the CSSOM, so no inline <script> or style attribute is needed and the
// strict CSP stays as it is.

import { applyTokens } from './apply'
import { parseCssHex } from './css-color'
import {
	type BrandPreset,
	brandPresetForSeed,
	brandPresetSeed,
	DEFAULT_BRAND_PRESET,
	DEFAULT_SEED,
	defaultSeedFor,
	parseBrandPreset,
} from './presets'
import { generateTheme, type ThemeScheme } from './scheme'
import { DEFAULT_THEME_STYLE, parseThemeStyle, type ThemeStyle } from './styles'

/** ThemeMode is what the person asked for; "system" follows the OS. */
export type ThemeMode = 'light' | 'dark' | 'system'

/** ThemeChoice is the stored state. A seed is a colour the person picked,
 * null is the explicit instance brand swatch, and a missing seed means no
 * colour was chosen yet: the instance preset or brand stylesheet applies. */
export interface ThemeChoice {
	seed?: string | null
	mode: ThemeMode
	style: ThemeStyle
}

/** ThemeState is the live choice: seed is the colour painted right now, null
 * meaning the instance brand stylesheet. */
export interface ThemeState {
	seed: string | null
	mode: ThemeMode
	style: ThemeStyle
}

/** THEME_STORAGE_KEY holds the choice; the language uses sealbox.lang. */
export const THEME_STORAGE_KEY = 'sealbox.theme'

/** MODES is the picker order of the appearance switch. */
export const MODES: readonly ThemeMode[] = ['light', 'dark', 'system'] as const

/** theme is the live choice; components read it, the setters write it. */
export const theme = $state<ThemeState>({
	seed: null,
	mode: 'system',
	style: DEFAULT_THEME_STYLE,
})

/**
 * painted is the polarity of the palette on the page right now. The tokens
 * live in the CSSOM, so no media query can say which one won: the brand mark
 * reads this object to pick the neutral body colour of the mark.
 */
export const painted = $state<{ dark: boolean }>({ dark: false })

/** BRAND_LINK is the stylesheet the layout mounts for instance branding. */
const BRAND_LINK = 'link[href="/brand.css"]'

/** brand holds the instance colour, read once before the first apply. It is
 * reactive so the picker shows the brand colour once it is known. */
const brand = $state<{ seed: string | null }>({ seed: null })

/** instance holds the server defaults the app falls back to when nobody has
 * chosen a colour yet, or when the operator locked the picker off. */
const instance = $state<{
	preset: BrandPreset
	hasBrandCSS: boolean
	themePicker: boolean
	style: ThemeStyle
}>({
	preset: DEFAULT_BRAND_PRESET,
	hasBrandCSS: false,
	themePicker: true,
	style: DEFAULT_THEME_STYLE,
})
let started = false
let hasStoredChoice = false
let hasSeedChoice = false

/** parseThemeChoice reads a stored value, ignoring anything malformed. */
export function parseThemeChoice(raw: string | null): ThemeChoice {
	const fallback: ThemeChoice = {
		mode: 'system',
		style: DEFAULT_THEME_STYLE,
	}
	if (!raw) return fallback
	let data: unknown
	try {
		data = JSON.parse(raw)
	} catch {
		return fallback
	}
	if (typeof data !== 'object' || data === null) return fallback
	const { seed, mode, style } = data as {
		seed?: unknown
		mode?: unknown
		style?: unknown
	}
	const choice: ThemeChoice = {
		mode: mode === 'light' || mode === 'dark' ? mode : 'system',
		style: parseThemeStyle(style),
	}
	if (Object.hasOwn(data, 'seed')) {
		if (seed === null) choice.seed = null
		else if (typeof seed === 'string') {
			const parsed = parseCssHex(seed)
			if (parsed !== null) choice.seed = parsed
		}
	}
	return choice
}

/** serializeThemeChoice is the inverse of parseThemeChoice: a missing seed
 * stays omitted, so no colour chosen yet never freezes the instance default. */
export function serializeThemeChoice(choice: ThemeChoice): string {
	return JSON.stringify({
		...(choice.seed !== undefined ? { seed: choice.seed } : {}),
		mode: choice.mode,
		style: choice.style,
	})
}

/**
 * initTheme loads the stored choice and paints the palette. The layout calls
 * it as its module loads, so the palette lands in the first frames; until the
 * brand stylesheet answers, the stylesheet keeps painting the default palette
 * rather than a wrong seed.
 */
export function initTheme(): void {
	if (started || typeof window === 'undefined') return
	started = true
	const raw = stored()
	hasStoredChoice = raw !== null
	const choice = parseThemeChoice(raw)
	theme.mode = choice.mode
	// No stored choice: the instance preset (or brand stylesheet if one is
	// configured) and style are the defaults. A stored choice carries a seed
	// only when the person picked a colour (null is the brand swatch); a
	// mode-only or style-only choice keeps following the instance default.
	theme.style = hasStoredChoice ? choice.style : instance.style
	if (hasStoredChoice && choice.seed !== undefined) {
		hasSeedChoice = true
		theme.seed = choice.seed
	} else {
		hasSeedChoice = false
		theme.seed = defaultSeed()
	}
	// Settle the polarity before the first paint: the palette itself waits for
	// the brand stylesheet, but the mark does not have to.
	painted.dark = resolvesDark(theme.mode)
	watchSystemScheme()
	void firstPaint()
}

/** applyInstanceBranding applies the server branding defaults once
 * /branding.json arrives. It never overrides a stored choice unless the
 * operator locked the picker off. */
export function applyInstanceBranding(next: {
	preset?: unknown
	hasBrandCSS?: boolean
	themePicker?: boolean
	themeStyle?: unknown
}): void {
	instance.preset = parseBrandPreset(next.preset ?? instance.preset)
	instance.hasBrandCSS = Boolean(next.hasBrandCSS)
	instance.themePicker = next.themePicker !== false
	instance.style = parseThemeStyle(next.themeStyle ?? instance.style)
	if (!started) return
	if (!instance.themePicker) {
		theme.seed = defaultSeed()
		theme.style = instance.style
		apply()
		return
	}
	if (!hasSeedChoice || !hasStoredChoice) {
		if (!hasSeedChoice) theme.seed = defaultSeed()
		if (!hasStoredChoice) theme.style = instance.style
		apply()
	}
}

/** setThemeSeed switches the palette to a seed, or null for the brand one. */
export function setThemeSeed(seed: string | null): void {
	theme.seed = seed === null ? null : parseCssHex(seed)
	hasStoredChoice = true
	hasSeedChoice = true
	persist()
	apply()
}

/** setThemePreset switches to one of the approved sealbox brand presets. */
export function setThemePreset(preset: BrandPreset): void {
	setThemeSeed(brandPresetSeed(preset))
}

/** setThemeMode switches between light, dark and the OS preference. It
 * persists the mode without freezing a colour the person did not pick. */
export function setThemeMode(mode: ThemeMode): void {
	theme.mode = mode
	hasStoredChoice = true
	persist()
	apply()
}

/** setThemeStyle switches between the Neutral and Material styles. */
export function setThemeStyle(style: ThemeStyle): void {
	theme.style = parseThemeStyle(style)
	hasStoredChoice = true
	persist()
	apply()
}

/** activeSeed is the seed currently generating the palette: the one the
 * person picked, else the instance brand colour, else the sealbox default. */
export function activeSeed(): string {
	return theme.seed ?? brand.seed ?? DEFAULT_SEED
}

/** brandSeedForSwatch is the instance brand colour the brand swatch paints:
 * the seed CSS reads once the brand stylesheet answers, else the default. */
export function brandSeedForSwatch(): string {
	return brand.seed ?? DEFAULT_SEED
}

/** schemeForSeed picks the Material scheme: the brand presets and the
 * instance brand keep their own colour (fidelity); a picked mood and the
 * generic swatches go through the tonal scheme. */
export function schemeForSeed(seed: string | null): ThemeScheme {
	if (seed === null) return 'fidelity'
	return brandPresetForSeed(seed) ? 'fidelity' : 'tonal'
}

/** resolvesDark turns the mode into the palette to paint. */
export function resolvesDark(mode: ThemeMode): boolean {
	if (mode === 'dark') return true
	if (mode === 'light') return false
	if (typeof window === 'undefined' || typeof window.matchMedia !== 'function')
		return false
	return window.matchMedia('(prefers-color-scheme: dark)').matches
}

/** defaultSeed is what an untouched browser paints: the configured brand
 * stylesheet when the operator mounted one, else the instance preset. */
function defaultSeed(): string | null {
	return defaultSeedFor(instance.preset, instance.hasBrandCSS)
}

/** firstPaint reads the brand colour and applies the palette once. */
async function firstPaint(): Promise<void> {
	brand.seed = (await brandColour()) ?? DEFAULT_SEED
	if (!hasSeedChoice) theme.seed = defaultSeed()
	if (!hasStoredChoice) theme.style = instance.style
	apply()
}

/**
 * apply repaints the palette for the current choice.
 *
 * The brand presets and the instance brand are promises: they keep their own
 * colour as the primary role (fidelity), so the chosen kit looks like the kit
 * after the palette is generated. A colour the person picked is a mood, so it
 * goes through the tonal scheme.
 */
function apply(): void {
	const dark = resolvesDark(theme.mode)
	painted.dark = dark
	if (typeof document === 'undefined') return
	applyTokens(
		generateTheme(activeSeed(), dark, schemeForSeed(theme.seed), theme.style),
		dark,
	)
}

/**
 * brandColour reads --brand, the instance colour: a SEALBOX_BRAND_CSS
 * stylesheet or the app.css default. It has to run before the first apply
 * (an applied --brand would be read back instead of the brand one) and after
 * the layout mounted the stylesheet it may come from. The cascade answers
 * with the colour of the scheme in effect, so a dark OS seeds the palette
 * from the dark brand variant: same hue, a tone the generator discards.
 */
async function brandColour(): Promise<string | null> {
	if (typeof document === 'undefined' || typeof getComputedStyle !== 'function')
		return null
	const link = await brandLink()
	if (!link) return null
	watchBrandSheet(link)
	if (!link.sheet) await stylesheetSettled(link)
	return readBrand()
}

/** readBrand reads --brand as the stylesheets resolve it. An inline --brand
 * from an earlier paint would win the cascade, so it steps aside for the read
 * and is painted again right after by apply(). */
function readBrand(): string | null {
	const root = document.documentElement
	const inline = root.style.getPropertyValue('--brand')
	if (inline) root.style.removeProperty('--brand')
	const value = getComputedStyle(root).getPropertyValue('--brand')
	if (inline) root.style.setProperty('--brand', inline)
	return parseCssHex(value)
}

/** watchBrandSheet adopts the brand colour when the stylesheet arrives after
 * the first paint or after the settle timeout, unless a custom seed was
 * chosen. The fallback painted at the timeout is never final. */
function watchBrandSheet(link: HTMLLinkElement): void {
	link.addEventListener('load', () => {
		const seed = readBrand()
		if (!seed) return
		brand.seed = seed
		if (!hasSeedChoice || theme.seed === null) apply()
	})
}

/** brandLink waits for the layout to mount the brand stylesheet. */
async function brandLink(): Promise<HTMLLinkElement | null> {
	for (let attempt = 0; attempt < 20; attempt++) {
		const link = document.querySelector<HTMLLinkElement>(BRAND_LINK)
		if (link) return link
		await nextFrame()
	}
	return null
}

/** stylesheetSettled resolves when the link loaded, failed, or took too long. */
function stylesheetSettled(link: HTMLLinkElement): Promise<void> {
	return new Promise((resolve) => {
		const done = (): void => {
			link.removeEventListener('load', done)
			link.removeEventListener('error', done)
			clearTimeout(timer)
			resolve()
		}
		const timer = setTimeout(done, 1000)
		link.addEventListener('load', done)
		link.addEventListener('error', done)
	})
}

/** nextFrame resolves on the next animation frame, before the next paint. */
function nextFrame(): Promise<void> {
	return new Promise((resolve) => {
		if (typeof requestAnimationFrame !== 'function') {
			resolve()
			return
		}
		requestAnimationFrame(() => resolve())
	})
}

/** watchSystemScheme repaints when the OS switches, in system mode only. */
function watchSystemScheme(): void {
	if (typeof window === 'undefined' || typeof window.matchMedia !== 'function')
		return
	window
		.matchMedia('(prefers-color-scheme: dark)')
		.addEventListener('change', () => {
			if (theme.mode === 'system') apply()
		})
}

/** stored reads the persisted choice; a blocked storage is simply empty. */
function stored(): string | null {
	try {
		return localStorage.getItem(THEME_STORAGE_KEY)
	} catch {
		return null
	}
}

/** persist saves the choice; not persisting it is fine. */
function persist(): void {
	try {
		localStorage.setItem(
			THEME_STORAGE_KEY,
			serializeThemeChoice({
				seed: hasSeedChoice ? theme.seed : undefined,
				mode: theme.mode,
				style: theme.style,
			}),
		)
	} catch {
		// Private mode or a full store: the choice still applies this session.
	}
}
