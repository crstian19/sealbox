// ScrambleText's markup, rendered without a browser: the layer it draws is
// hidden from assistive tech and carries nothing but glyphs, the whitespace of
// the text stays where it was, and text that looks like markup stays text.

import { render } from 'svelte/server'
import { describe, expect, it } from 'vitest'
import ScrambleText from './ScrambleText.svelte'
import { GLYPHS } from './scramble'

/** LAYER is the opening tag of the animated layer. */
const LAYER = /<div[^>]*data-testid="scramble"[^>]*>/

/** glyphsOf is the text of the layer's pre, as the reader would see it. The
 * only escape a glyph needs is the ampersand. */
function glyphsOf(text: string): string {
	const { body } = render(ScrambleText, { props: { text } })
	const opening = body.match(LAYER)?.[0] ?? ''
	const start = opening.length > 0 ? body.indexOf(opening) + opening.length : -1
	const pre =
		start > 0 ? body.slice(start).match(/<pre[^>]*>([^<]*)<\/pre>/) : null
	return (pre?.[1] ?? '').replaceAll('&amp;', '&')
}

describe('ScrambleText', () => {
	it('hides the layer from assistive tech', () => {
		const { body } = render(ScrambleText, { props: { text: 'Hk7!vR2#pLq9' } })
		const opening = body.match(LAYER)?.[0] ?? ''
		expect(opening).not.toBe('')
		expect(opening).toContain('aria-hidden="true"')
		// The real text is the page's own element, never this one: the layer
		// only ever carries glyphs.
		expect(body).not.toContain('Hk7!vR2#pLq9')
	})

	it('paints glyphs of the same length and keeps the whitespace', () => {
		const text = 'db-prod admin: Hk7!vR2#pLq9\n\tsecond line'
		const glyphs = glyphsOf(text)
		expect(Array.from(glyphs)).toHaveLength(Array.from(text).length)
		for (const [at, character] of Array.from(text).entries()) {
			if (!/\s/.test(character)) continue
			expect(Array.from(glyphs)[at]).toBe(character)
		}
		for (const character of glyphs) {
			expect(GLYPHS.includes(character) || /\s/.test(character)).toBe(true)
		}
	})

	it('draws no layer for an empty text', () => {
		const { body } = render(ScrambleText, { props: { text: '' } })
		expect(body).not.toContain('data-testid="scramble"')
	})

	it('keeps markup in the text as characters', () => {
		const { body } = render(ScrambleText, {
			props: { text: '<script>alert(1)</script><img src=x><svg/onload=1>' },
		})
		// Every character of the text is scrambled here, and a glyph is painted
		// as text: nothing the text carried can turn into an element.
		for (const tag of ['<script', '<img', '<svg', '<iframe', 'onload=']) {
			expect(body).not.toContain(tag)
		}
	})
})
