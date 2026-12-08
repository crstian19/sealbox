import { describe, expect, it, vi } from 'vitest'
import { de } from './i18n/de'
import { en } from './i18n/en'
import { es } from './i18n/es'
import { fr } from './i18n/fr'
import { pt } from './i18n/pt'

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
