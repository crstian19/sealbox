/**
 * The email handover is a `mailto:` URL, which means every part goes through
 * percent-encoding exactly once: a link that carries `#1.<key>` must arrive
 * whole in the body, and the subject and the body must not leak into each
 * other. These tests read the URL back the way a mail client does.
 */

import * as fc from 'fast-check'
import { describe, expect, it } from 'vite-plus/test'
import { de } from './i18n/de'
import { en } from './i18n/en'
import { es } from './i18n/es'
import { fr } from './i18n/fr'
import { pt } from './i18n/pt'
import { type EmailShare, emailBody, mailtoHref } from './share'

const share: EmailShare = {
	subject: 'A secret for you',
	intro: 'I shared a secret with you. Open this link to read it:',
	note: 'The link works for the number of views I chose.',
}

/** parseMailto reads the URL back: the subject and the body, decoded. */
function parseMailto(href: string): { subject: string; body: string } {
	expect(href.startsWith('mailto:?')).toBe(true)
	const query = href.slice('mailto:?'.length)
	const params = new URLSearchParams(query)
	return {
		subject: params.get('subject') ?? '',
		body: params.get('body') ?? '',
	}
}

describe('mailto sharing', () => {
	it('keeps the subject and the body apart', () => {
		const href = mailtoHref(share, 'https://sealbox.example/s/x#1.K')
		const parsed = parseMailto(href)
		expect(parsed.subject).toBe(share.subject)
		expect(parsed.body).toBe(
			emailBody(share, 'https://sealbox.example/s/x#1.K'),
		)
	})

	it('sends the link whole, key fragment included', () => {
		const link = `https://sealbox.example/s/abcdefghijklmnopqrstuv#1.${'A'.repeat(43)}`
		const { body } = parseMailto(mailtoHref(share, link))
		expect(body).toContain(link)
		// The fragment is part of the message, not the end of the URL.
		expect(body).toContain('#1.')
		expect(body.split('\n')).toContain(link)
	})

	it('adds the password line only when there is one', () => {
		const link = 'https://sealbox.example/s/x#1.K'
		const note =
			'It will ask for a password, which I am sending you separately.'
		const withPassword = { ...share, passwordNote: note }
		expect(emailBody(withPassword, link).endsWith(`\n\n${note}`)).toBe(true)
		expect(parseMailto(mailtoHref(withPassword, link)).body).toContain(note)
		expect(emailBody(share, link)).not.toContain(note)
	})

	it('leaves no bare separator from the link in the URL', () => {
		const link = 'https://sealbox.example/r/x?a=1&b=2#2.frag/ment+plus'
		const href = mailtoHref(share, link)
		const query = href.slice('mailto:?'.length)
		// One '?' and one '&' separate the two parameters, and nothing else.
		expect(query.split('?')).toHaveLength(1)
		expect(query.split('&')).toHaveLength(2)
		expect(parseMailto(href).body).toContain(link)
	})

	it('survives any link, for any characters it may carry', async () => {
		await fc.assert(
			fc.property(
				fc.webUrl(),
				fc.string({ minLength: 1, maxLength: 60 }),
				(origin, fragment) => {
					const link = `${origin}#1.${fragment}`
					const { body } = parseMailto(mailtoHref(share, link))
					// The link is a line of its own in the message, whatever
					// the fragment held (newlines included).
					expect(body.startsWith(`${share.intro}\n\n`)).toBe(true)
					expect(body.endsWith(`\n\n${share.note}`)).toBe(true)
					expect(body).toContain(link)
				},
			),
		)
	})
})

describe('the wording of the message', () => {
	// The message carries the key inside its link, so a line that offers the
	// key another way contradicts it.
	it.each([
		['en', en, /\bkey\b/i],
		['es', es, /\bclave\b/i],
		['fr', fr, /clé/i],
		['de', de, /schlüssel/i],
		['pt', pt, /\bchave\b/i],
	] as const)('%s does not offer the key apart', (_, dict, key) => {
		const share = {
			subject: dict.emailSubject,
			intro: dict.emailIntro,
			note: dict.emailNote,
		}
		expect(emailBody(share, 'LINK')).not.toMatch(key)
	})
})
