import { describe, expect, it, vi } from 'vite-plus/test'
import { de } from './i18n/de'
import { en } from './i18n/en'
import { es } from './i18n/es'
import { fr } from './i18n/fr'
import { pt } from './i18n/pt'
import { dateLocale, formatDateTime, i18n, pickLang } from './i18n.svelte.ts'

const dictionaries: Record<string, Record<string, string>> = { es, fr, de, pt }

/** placeholders returns the {name} slots of a string, sorted. */
function placeholders(s: string): string[] {
	const names = [...s.matchAll(/\{(\w+)\}/g)].map((m) => m[1] ?? '')
	return [...new Set(names)].sort()
}

describe.each(Object.entries(dictionaries))('%s dictionary', (code, dict) => {
	it('has every key English has', () => {
		const missing = Object.keys(en).filter((key) => !(key in dict))
		expect(missing).toEqual([])
	})

	it('invents no key English does not have', () => {
		const extra = Object.keys(dict).filter((key) => !Object.hasOwn(en, key))
		expect(extra).toEqual([])
	})

	it('fills the same placeholders as English, key by key', () => {
		const mismatched: string[] = []
		for (const [key, source] of Object.entries(en)) {
			const translated = dict[key]
			if (translated === undefined) continue
			const want = placeholders(source)
			const got = placeholders(translated)
			if (want.join() !== got.join()) {
				mismatched.push(
					`${code}.${key}: want {${want.join(',')}} got {${got.join(',')}}`,
				)
			}
		}
		expect(mismatched).toEqual([])
	})

	it('translates every non-empty string', () => {
		const blank = Object.entries(dict)
			.filter(([, value]) => value.trim() === '')
			.map(([key]) => key)
		expect(blank).toEqual([])
	})
})

describe('copy that names files and nominal labels', () => {
	it('mentions files in respondLead in every language', () => {
		expect(en.respondLead).toContain('files')
		expect(es.respondLead).toContain('archivos')
		expect(fr.respondLead).toContain('fichiers')
		expect(de.respondLead).toContain('Dateien')
		expect(pt.respondLead).toContain('ficheiros')
	})

	it('labels the manage link as a noun in German, French and Portuguese', () => {
		expect(de.manageTitle).toBe('Verwaltungslink')
		expect(fr.manageTitle).toBe('Lien de gestion')
		expect(pt.manageTitle).toBe('Ligação de gestão')
	})

	it('names the link to send and the private link for you apart', () => {
		expect(en.copyLink).toBe('Link to send')
		expect(en.manageTitle).toBe('Private link for you')
		expect(es.copyLink).toBe('Enlace para enviar')
		expect(es.manageTitle).toBe('Enlace privado para ti')
		for (const dict of [en, es, fr, de, pt]) {
			expect(dict.copyLink).not.toBe(dict.manageTitle)
		}
	})
})

describe('initial language without navigator.language', () => {
	it('falls back to English instead of throwing', async () => {
		// Node and some test runtimes expose a navigator with no language.
		vi.resetModules()
		vi.stubGlobal('navigator', {})
		try {
			const mod = await import('./i18n.svelte.ts')
			expect(mod.i18n.lang).toBe('en')
		} finally {
			vi.unstubAllGlobals()
		}
	})
})

describe('document language sync (WCAG 3.1.1)', () => {
	it('sets <html lang> to the initial language at module load', async () => {
		vi.resetModules()
		vi.stubGlobal('navigator', { language: 'es-ES' })
		const doc = { documentElement: { lang: 'en' } }
		vi.stubGlobal('document', doc)
		try {
			await import('./i18n.svelte.ts')
			// The UI renders Spanish from the browser locale: the document
			// language must follow from the first render, not wait for the
			// language select.
			expect(doc.documentElement.lang).toBe('es')
		} finally {
			vi.unstubAllGlobals()
		}
	})

	it('reads the whole list, so a second language sealbox has is used', async () => {
		vi.resetModules()
		vi.stubGlobal('navigator', {
			language: 'ca-ES',
			languages: ['ca-ES', 'es-ES', 'en'],
		})
		const doc = { documentElement: { lang: 'en' } }
		vi.stubGlobal('document', doc)
		try {
			const mod = await import('./i18n.svelte.ts')
			expect(mod.i18n.lang).toBe('es')
			expect(doc.documentElement.lang).toBe('es')
		} finally {
			vi.unstubAllGlobals()
		}
	})

	it('follows setLang', async () => {
		vi.resetModules()
		vi.stubGlobal('navigator', {})
		const doc = { documentElement: { lang: 'en' } }
		vi.stubGlobal('document', doc)
		try {
			const mod = await import('./i18n.svelte.ts')
			mod.setLang('de')
			expect(doc.documentElement.lang).toBe('de')
		} finally {
			vi.unstubAllGlobals()
		}
	})

	it('follows applyDefaultLang', async () => {
		vi.resetModules()
		vi.stubGlobal('navigator', { language: 'ja-JP' })
		const doc = { documentElement: { lang: 'en' } }
		vi.stubGlobal('document', doc)
		try {
			const mod = await import('./i18n.svelte.ts')
			mod.applyDefaultLang('pt')
			expect(doc.documentElement.lang).toBe('pt')
		} finally {
			vi.unstubAllGlobals()
		}
	})
})

describe('pickLang', () => {
	it.each([
		// saved, browser, instance default, expected
		['de', ['fr-FR'], 'es', 'de'],
		[null, ['fr-FR'], 'es', 'fr'],
		[null, ['ja-JP'], 'es', 'es'],
		[null, [], 'pt', 'pt'],
		[null, ['ja'], 'xx', 'en'],
		['xx', ['ja'], 'es', 'es'],
		// The first language sealbox has wins, not the first of the list.
		[null, ['ca-ES', 'es-ES', 'en'], 'en', 'es'],
		[null, ['gl', 'pt-BR', 'es'], 'en', 'pt'],
		[null, ['ja', 'ko'], 'fr', 'fr'],
		['en', ['ca', 'es'], 'de', 'en'],
	])(
		'saved %s, browser %s, default %s → %s',
		(saved, browser, fallback, want) => {
			expect(pickLang(saved, browser, fallback)).toBe(want)
		},
	)
})

describe('instance default language', () => {
	it('applies when the browser language is not supported and nothing is saved', async () => {
		vi.resetModules()
		vi.stubGlobal('navigator', { language: 'ja-JP' })
		try {
			const mod = await import('./i18n.svelte.ts')
			expect(mod.i18n.lang).toBe('en')
			mod.applyDefaultLang('es')
			expect(mod.i18n.lang).toBe('es')
		} finally {
			vi.unstubAllGlobals()
		}
	})

	it('never overrides a supported browser language', async () => {
		vi.resetModules()
		vi.stubGlobal('navigator', { language: 'fr-FR' })
		try {
			const mod = await import('./i18n.svelte.ts')
			mod.applyDefaultLang('es')
			expect(mod.i18n.lang).toBe('fr')
		} finally {
			vi.unstubAllGlobals()
		}
	})
})

describe('dates', () => {
	it('keeps the regional habits only when the browser speaks the UI language', () => {
		expect(dateLocale('en', ['en-GB'])).toBe('en-GB')
		expect(dateLocale('es', ['es-MX'])).toBe('es-MX')
		expect(dateLocale('es', ['ca-ES', 'es-MX'])).toBe('es-MX')
		expect(dateLocale('es', ['en-US'])).toBe('es')
		expect(dateLocale('de', [])).toBe('de')
	})

	it('writes the month in the language of the UI, not of the browser', () => {
		vi.stubGlobal('navigator', { language: 'en-US' })
		const before = i18n.lang
		const august = new Date(2026, 7, 16, 10, 57)
		const month = {
			en: 'Aug',
			es: 'ago',
			fr: 'août',
			de: '16.08.2026',
		} as const
		for (const [lang, want] of Object.entries(month)) {
			i18n.lang = lang as keyof typeof month
			expect(formatDateTime(august)).toContain(want)
		}
		i18n.lang = before
		vi.unstubAllGlobals()
	})
})
