import { readdirSync, readFileSync } from 'node:fs'
import { join } from 'node:path'
import { fileURLToPath } from 'node:url'
import { describe, expect, it } from 'vitest'

/**
 * A direction is a composition and a type scale, not a palette: it paints with
 * the theme tokens the person picked (daisyUI --color-*, the sealbox --brand*
 * and surface tokens, the --aurora-* aliases). A literal colour in one of
 * these files would stop the theme picker and SEALBOX_BRAND_* from repainting
 * that direction, so the stylesheets are checked instead of trusted.
 *
 * `color-mix()` with a token is fine (`transparent`, `black` and `white` in a
 * mix are shades, not palette entries).
 */

const HERE = fileURLToPath(new URL('.', import.meta.url))

/** LITERAL matches a hard-coded colour: hex, oklch, rgb(a), hsl(a). */
const LITERAL = /(#[0-9a-f]{3,8}\b|oklch\(|\brgba?\(|\bhsla?\()/i

/** ALLOWED lines paint no colour at all: a color-mix() of a token, and an
 * alpha mask (black to transparent, an opacity ramp). */
const ALLOWED = [/^color-mix\(/i, /^mask-image:/i, /^-webkit-mask:/i]

function stylesheets(dir: string): string[] {
	return readdirSync(dir, { withFileTypes: true }).flatMap((entry) => {
		const path = join(dir, entry.name)
		if (entry.isDirectory()) return stylesheets(path)
		return entry.name.endsWith('.css') ? [path] : []
	})
}

describe('direction stylesheets', () => {
	const files = stylesheets(HERE)

	it('has one stylesheet per direction', () => {
		const names = files.map((file) => file.slice(HERE.length))
		expect(names).toEqual(['a/a.css', 'b/b.css', 'c/c.css'])
	})

	it('paints only with theme tokens', () => {
		const offenders: string[] = []
		for (const file of files) {
			readFileSync(file, 'utf8')
				.split('\n')
				.forEach((line, index) => {
					// Comments explain the direction, they do not paint.
					const code = line.replace(/\/\*.*?\*\//g, '')
					if (!LITERAL.test(code)) return
					if (ALLOWED.some((allowed) => allowed.test(code.trim()))) return
					offenders.push(
						`${file.slice(HERE.length)}:${index + 1}: ${code.trim()}`,
					)
				})
		}
		expect(
			offenders,
			'a direction takes its colours from the theme tokens (--color-*, --brand*, --surface, --line, --text, --aurora-*): use the token or a color-mix() of it, so a brand seed or the theme picker repaints this direction too',
		).toEqual([])
	})
})
