import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { describe, expect, it } from 'vite-plus/test'
import { FILES, logoFile, logoWidth, RATIO, type Variant } from './logo'
import {
	BODY_PATH,
	FLIPPER_PATH,
	WORDMARK_PATH,
	WORDMARK_TRANSFORM,
} from './logo-paths'

/** STATIC is the directory the server embeds and serves, resolved from this
 * file so the test does not depend on the working directory. */
const STATIC = fileURLToPath(new URL('../../static', import.meta.url))

/** readAsset returns the bytes of a /path served from static/. */
function readAsset(path: string): string {
	return readFileSync(`${STATIC}${path}`, 'utf8')
}

const VARIANTS: readonly Variant[] = ['symbol', 'lockup']

describe('logo files', () => {
	it('ships every asset the mark can ask for', () => {
		for (const variant of [...VARIANTS, 'tile'] as const) {
			for (const polarity of ['light', 'dark'] as const) {
				const path = FILES[variant][polarity]
				expect(path.startsWith('/logo/'), path).toBe(true)
				expect(readAsset(path), path).toMatch(/^<svg[\s>]/)
			}
		}
	})

	it('keeps the approved colours: ink and paper bodies, acid flipper', () => {
		for (const variant of VARIANTS) {
			const light = readAsset(FILES[variant].light)
			expect(light, `${variant} on light`).toContain('fill="#111111"')
			expect(light, `${variant} on light`).toContain('fill="#B4F23A"')
			const dark = readAsset(FILES[variant].dark)
			expect(dark, `${variant} on dark`).toContain('fill="#F5F5F0"')
			expect(dark, `${variant} on dark`).toContain('fill="#B4F23A"')
			// A light-body mark on a dark surface, and the other way round,
			// would leave the seal invisible in one of the two themes.
			expect(dark, `${variant} on dark`).not.toContain('fill="#111111"')
		}
	})

	it('keeps the tile readable on either surface', () => {
		// The tile is what the mark shrinks to where the illustration alone is
		// not legible: an ink plate, a paper seal and the flipper, so it never
		// depends on the surface behind it.
		const tile = readAsset(FILES.tile.light)
		expect(tile).toContain('fill="#111111"')
		expect(tile).toContain('fill="#F5F5F0"')
		expect(tile).toContain('fill="#B4F23A"')
		expect(FILES.tile.dark).toBe(FILES.tile.light)
	})

	it('picks the asset from the polarity, not from the mode name', () => {
		for (const variant of VARIANTS) {
			expect(logoFile(variant, false)).toBe(FILES[variant].light)
			expect(logoFile(variant, true)).toBe(FILES[variant].dark)
		}
	})

	it('keeps the box the asset fills, so the header never shifts', () => {
		for (const variant of VARIANTS) {
			const svg = readAsset(FILES[variant].light)
			const viewBox = /viewBox="0 0 ([\d.]+) ([\d.]+)"/.exec(svg)
			expect(viewBox, `${variant} has a viewBox`).not.toBeNull()
			const width = Number(viewBox?.[1])
			const height = Number(viewBox?.[2])
			expect(RATIO[variant]).toBeCloseTo(width / height, 2)
		}
	})

	it('reuses the exact path data of the static artwork inline', () => {
		const paths = (svg: string): string[] =>
			[...svg.matchAll(/<path[^>]* d="([^"]+)"/gs)].map((match) =>
				(match[1] ?? '').replace(/\s+/g, ' ').trim(),
			)
		const symbol = paths(readAsset(FILES.symbol.light))
		expect(symbol[0]).toBe(BODY_PATH)
		expect(symbol[1]).toBe(FLIPPER_PATH)
		const lockup = paths(readAsset(FILES.lockup.light))
		expect(lockup[0]).toBe(BODY_PATH)
		expect(lockup[1]).toBe(FLIPPER_PATH)
		expect(lockup[2]).toBe(WORDMARK_PATH)
	})

	it('rests the wordmark on the same line in every copy of the lockup', () => {
		// The seal's belly and tail end near y = 252. A wordmark lined up with
		// the flipper tip (y = 260) looks as if it had slipped below the seal.
		expect(WORDMARK_TRANSFORM).toBe('translate(400.6,251.0)')
		const root = fileURLToPath(new URL('../../..', import.meta.url))
		for (const file of [
			'web/static/logo/lockup-horizontal-color.svg',
			'web/static/logo/lockup-horizontal-on-dark.svg',
			'web/static/logo/lockup-horizontal-badge.svg',
			'assets/lockup-horizontal-color.svg',
			'assets/lockup-horizontal-on-dark.svg',
			'assets/lockup-horizontal-badge.svg',
			'site/src/assets/sealbox-lockup-light.svg',
			'site/src/assets/sealbox-lockup-dark.svg',
		]) {
			expect(readFileSync(`${root}/${file}`, 'utf8'), file).toContain(
				`transform="${WORDMARK_TRANSFORM}"`,
			)
		}
	})

	it('rounds the width so the mark stays crisp', () => {
		expect(logoWidth('symbol', 30)).toBe(30)
		expect(logoWidth('lockup', 30)).toBe(104)
		for (const height of [14, 16, 22, 28, 30, 32]) {
			expect(
				Number.isInteger(logoWidth('lockup', height)),
				String(height),
			).toBe(true)
		}
	})
})
