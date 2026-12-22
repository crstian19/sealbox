// Language handling. Every dictionary lives in its own file under ./i18n/
// and is typed against ./i18n/en.ts, so a dictionary that misses or invents a
// key fails the type check. A key missing at runtime falls back to English, so
// a partial translation never shows a raw key.

import { de } from './i18n/de'
import { en, type Key } from './i18n/en'
import { es } from './i18n/es'
import { fr } from './i18n/fr'
import { pt } from './i18n/pt'

export type Lang = 'en' | 'es' | 'fr' | 'de' | 'pt'

/** LANGS lists every language in the order the picker shows it, named in that
 * language so a reader finds their own without translating. */
export const LANGS: readonly { code: Lang; label: string }[] = [
	{ code: 'en', label: 'English' },
	{ code: 'es', label: 'Español' },
	{ code: 'fr', label: 'Français' },
	{ code: 'de', label: 'Deutsch' },
	{ code: 'pt', label: 'Português' },
]

const dictionaries: Record<Lang, Record<Key, string>> = { en, es, fr, de, pt }

/** isLang reports whether v is a supported language code. */
export function isLang(v: string): v is Lang {
	return Object.hasOwn(dictionaries, v)
}

/** baseLang is the language of a browser tag without its region: es-MX is es. */
function baseLang(tag: string): string {
	return tag.toLowerCase().split('-')[0] ?? ''
}

/**
 * pickLang chooses the interface language: the visitor's saved choice, then
 * the first language of the browser's list that sealbox has, then the instance
 * default the operator configured (SEALBOX_DEFAULT_LANG), then English.
 */
export function pickLang(
	saved: string | null,
	browser: readonly string[],
	fallback: string,
): Lang {
	if (saved && isLang(saved)) return saved
	for (const tag of browser) {
		const base = baseLang(tag)
		if (isLang(base)) return base
	}
	return isLang(fallback) ? fallback : 'en'
}

function savedLang(): string | null {
	try {
		return localStorage.getItem('sealbox.lang')
	} catch {
		// Storage can be blocked; fall through to the browser language.
		return null
	}
}

/** browserLangs is the reader's list of languages, most wanted first. */
function browserLangs(): readonly string[] {
	if (typeof navigator === 'undefined') return []
	if (navigator.languages?.length) return navigator.languages
	// Node and some test runtimes expose a navigator without a language.
	return navigator.language ? [navigator.language] : []
}

function initialLang(): Lang {
	return pickLang(savedLang(), browserLangs(), 'en')
}

export const i18n = $state({ lang: initialLang() })

// The document language follows the UI from the first render (WCAG 3.1.1):
// app.html ships lang="en", and a browser that renders the UI in another
// language would mismatch until the visitor changed the language by hand.
if (typeof document !== 'undefined') document.documentElement.lang = i18n.lang

export function setLang(lang: Lang): void {
	i18n.lang = lang
	document.documentElement.lang = lang
	try {
		localStorage.setItem('sealbox.lang', lang)
	} catch {
		// Not persisting the choice is fine.
	}
}

/**
 * applyDefaultLang applies the instance default language once branding has
 * loaded. It only changes the language when neither a saved choice nor the
 * browser language picked it, and it does not store anything, so the visitor's
 * own choice still wins on the next visit.
 */
export function applyDefaultLang(fallback: string): void {
	const lang = pickLang(savedLang(), browserLangs(), fallback)
	if (lang === i18n.lang) return
	i18n.lang = lang
	if (typeof document !== 'undefined') document.documentElement.lang = lang
}

/**
 * dateLocale is the locale dates are written in: the language of the UI, with
 * the regional habits of the browser (en-GB, es-MX) when its list has that
 * language.
 */
export function dateLocale(lang: Lang, browser: readonly string[]): string {
	return browser.find((tag) => baseLang(tag) === lang) ?? lang
}

/** formatDateTime writes a date and time in the current language. */
export function formatDateTime(date: Date): string {
	return new Intl.DateTimeFormat(dateLocale(i18n.lang, browserLangs()), {
		dateStyle: 'medium',
		timeStyle: 'short',
	}).format(date)
}

/** t returns the string for key in the current language, filling {name} slots. */
export function t(
	key: Key,
	vars: Record<string, string | number> = {},
): string {
	const s: string = dictionaries[i18n.lang][key] ?? en[key]
	return s.replace(/\{(\w+)\}/g, (_, name: string) => String(vars[name] ?? ''))
}

/** duration renders an expiry choice in seconds as words. */
export function duration(seconds: number): string {
	const h = seconds / 3600
	if (h < 24) return h === 1 ? t('hour') : t('hours', { n: h })
	const d = h / 24
	if (d === 7) return t('week')
	return d === 1 ? t('day') : t('days', { n: d })
}
