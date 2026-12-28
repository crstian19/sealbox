import { afterEach, describe, expect, it, vi } from 'vite-plus/test'
import { copyFailedLabel, selectionHolds } from './clipboard'
import { i18n } from './i18n.svelte.ts'

afterEach(() => {
	vi.unstubAllGlobals()
	i18n.lang = 'en'
})

describe('copyFailedLabel', () => {
	it('names Ctrl outside a Mac', () => {
		vi.stubGlobal('navigator', { platform: 'Linux x86_64' })
		expect(copyFailedLabel()).toBe('Press Ctrl+C to copy')
	})

	it('names Cmd on a Mac', () => {
		vi.stubGlobal('navigator', { platform: 'MacIntel' })
		expect(copyFailedLabel()).toBe('Press Cmd+C to copy')
	})

	it('names no key on a touch screen', () => {
		vi.stubGlobal('matchMedia', () => ({ matches: true }))
		expect(copyFailedLabel()).toBe('Copy the selected text')
	})

	it('follows the interface language', () => {
		vi.stubGlobal('navigator', { platform: 'Linux x86_64' })
		i18n.lang = 'es'
		expect(copyFailedLabel()).toBe('Pulsa Ctrl+C para copiar')
	})

	it('names Strg in German outside a Mac', () => {
		vi.stubGlobal('navigator', { platform: 'Linux x86_64' })
		i18n.lang = 'de'
		expect(copyFailedLabel()).toBe('Strg+C drücken zum Kopieren')
	})

	it('keeps Cmd on a Mac in German', () => {
		vi.stubGlobal('navigator', { platform: 'MacIntel' })
		i18n.lang = 'de'
		expect(copyFailedLabel()).toBe('Cmd+C drücken zum Kopieren')
	})
})

describe('selectionHolds', () => {
	it('accepts the whole text regardless of whitespace', () => {
		vi.stubGlobal('window', {
			getSelection: () => ({ toString: () => 'one\n two  three' }),
		})
		expect(selectionHolds('one two three')).toBe(true)
	})

	it('rejects a partial selection', () => {
		vi.stubGlobal('window', {
			getSelection: () => ({ toString: () => 'one two' }),
		})
		expect(selectionHolds('one two three')).toBe(false)
	})
})
