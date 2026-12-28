import { afterEach, describe, expect, it } from 'vite-plus/test'
import { deleteFailure, failure, rateLimitMessage } from './errors'
import { de } from './i18n/de'
import { en } from './i18n/en'
import { es } from './i18n/es'
import { fr } from './i18n/fr'
import { pt } from './i18n/pt'
import { i18n } from './i18n.svelte'
import { Backend, Network } from './sealbox'

afterEach(() => {
	i18n.lang = 'en'
})

describe('failure', () => {
	it('says what happened on a network or backend fault', () => {
		expect(failure(new Network(), 'createFailed').message).toBe(en.networkDown)
		expect(failure(new Backend(), 'createFailed').message).toBe(en.backendDown)
	})
})

describe('rateLimitMessage', () => {
	it('uses seconds under a minute and minutes from a minute on', () => {
		const dictionaries = { en, es, fr, de, pt }
		for (const [lang, dict] of Object.entries(dictionaries)) {
			i18n.lang = lang as keyof typeof dictionaries
			expect(rateLimitMessage(45)).toBe(dict.tooMany.replace('{s}', '45'))
			expect(rateLimitMessage(59)).toBe(dict.tooMany.replace('{s}', '59'))
			expect(rateLimitMessage(60)).toBe(dict.tooManyMinute)
			expect(rateLimitMessage(120)).toBe(
				dict.tooManyMinutes.replace('{n}', '2'),
			)
			expect(rateLimitMessage(2596)).toBe(
				dict.tooManyMinutes.replace('{n}', '43'),
			)
		}
	})
})

describe('deleteFailure', () => {
	it('does not claim the secret is still there when no answer came', () => {
		for (const err of [
			new Network(),
			new DOMException('signal timed out', 'TimeoutError'),
		]) {
			expect(deleteFailure(err)).toContain('may be deleted already')
		}
	})

	it('says it was not deleted when the server refused', () => {
		expect(deleteFailure(new Backend())).toBe(
			'The secret could not be deleted. Try again in a moment.',
		)
	})
})
