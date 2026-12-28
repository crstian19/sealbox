import { existsSync, readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { describe, expect, it } from 'vite-plus/test'

// The shell links the tab icons and the web manifest by hand (web/src/app.html)
// and nothing else checks them, so a renamed or missing file leaves a broken
// tab icon in every browser and no test notices. These pin both directions:
// every asset the shell names exists in static/, and the manifest it links is
// the sealbox one.

const SRC = fileURLToPath(new URL('..', import.meta.url))
const STATIC = fileURLToPath(new URL('../../static', import.meta.url))

const shell = readFileSync(`${SRC}/app.html`, 'utf8')

/** hrefs are the root-relative resources the shell links. */
function hrefs(): string[] {
	return [...shell.matchAll(/href="\/([^"]*)"/g)].flatMap((m) =>
		m[1] ? [m[1]] : [],
	)
}

describe('shell head', () => {
	it('points every link at a file static/ serves', () => {
		const linked = hrefs()
		expect(linked).toContain('favicon.svg')
		expect(linked).toContain('favicon.ico')
		expect(linked).toContain('apple-touch-icon.png')
		expect(linked).toContain('site.webmanifest')
		for (const path of linked) {
			expect(existsSync(`${STATIC}/${path}`), `/static/${path}`).toBe(true)
		}
	})

	it('declares the icon set, the manifest and the tile colour', () => {
		expect(shell).toContain('<link rel="icon" href="/favicon.svg"')
		expect(shell).toContain('<link rel="icon" href="/favicon.ico"')
		expect(shell).toContain('<link rel="manifest" href="/site.webmanifest" />')
		expect(shell).toContain('<meta name="theme-color" content="#111111" />')
	})

	it('keeps the ink tile as the vector favicon', () => {
		const svg = readFileSync(`${STATIC}/favicon.svg`, 'utf8')
		expect(svg).toContain('fill="#111111"')
		expect(svg).toContain('fill="#F5F5F0"')
		expect(svg).toContain('viewBox="0 0 256 256"')
	})
})

describe('web manifest', () => {
	const manifest = JSON.parse(
		readFileSync(`${STATIC}/site.webmanifest`, 'utf8'),
	) as {
		name: string
		theme_color: string
		icons: { src: string; sizes: string; purpose?: string }[]
	}

	it('describes the sealbox app', () => {
		expect(manifest.name).toBe('sealbox')
		expect(manifest.theme_color).toBe('#111111')
	})

	it('ships the 192, 512 and maskable icons it names', () => {
		const sizes = manifest.icons.map((icon) => icon.sizes)
		expect(sizes).toContain('192x192')
		expect(sizes).toContain('512x512')
		expect(manifest.icons.some((icon) => icon.purpose === 'maskable')).toBe(
			true,
		)
		for (const icon of manifest.icons) {
			const path = icon.src.replace(/^\//, '')
			expect(existsSync(`${STATIC}/${path}`), `/static/${path}`).toBe(true)
		}
	})
})
