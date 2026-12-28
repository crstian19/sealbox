import { Hct } from '@material/material-color-utilities'
import * as fc from 'fast-check'
import { describe, expect, it } from 'vite-plus/test'
import { contrastRatio, MIN_CONTRAST_AA } from './contrast'
import { BRAND_PRESET_SEEDS, DEFAULT_SEED, PRESETS } from './presets'
import { CONTENT_PAIRS, generateTheme, type ThemeScheme } from './scheme'
import type { ThemeStyle } from './styles'

/** SCHEMES is every scheme the app can build: the tonal one for a colour the
 * person picked, fidelity for the instance brand colour. */
const SCHEMES: readonly ThemeScheme[] = ['tonal', 'fidelity']

/** BRAND_SEEDS are vivid company colours: the fidelity scheme is checked on
 * them, so a brand keeps its own colour after the palette is generated. */
const BRAND_SEEDS = [
	'#6a1fd0',
	'#e11d48',
	'#0f9d58',
	'#f59e0b',
	'#06b6d4',
	'#2563eb',
	'#b91c1c',
	'#d946ef',
] as const

/** BRAND_MAX_DELTA_E is the CIE76 distance a fidelity primary may sit at:
 * Material moves the tone to its own ladder, so some lightness travel is
 * expected (a vivid yellow is the worst case), but the colour stays itself. */
const BRAND_MAX_DELTA_E = 45
/** BRAND_MAX_HUE is the hue drift in degrees (HCT hue). */
const BRAND_MAX_HUE = 2

/** argb and components read the hex both distances need. */
function components(hex: string): [number, number, number] {
	const value = Number.parseInt(hex.replace('#', ''), 16)
	return [(value >> 16) & 255, (value >> 8) & 255, value & 255]
}

/** linear turns one sRGB channel into linear light (IEC 61966-2-1). */
function linear(channel: number): number {
	const c = channel / 255
	return c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4
}

/** lab converts a hex colour to CIE L*a*b* (D65), the space ΔE76 lives in. */
function lab(hex: string): [number, number, number] {
	const [r, g, b] = components(hex).map(linear) as [number, number, number]
	const x = (0.4124 * r + 0.3576 * g + 0.1805 * b) / 0.95047
	const y = 0.2126 * r + 0.7152 * g + 0.0722 * b
	const z = (0.0193 * r + 0.1192 * g + 0.9505 * b) / 1.08883
	const f = (t: number) => (t > 0.008856 ? Math.cbrt(t) : 7.787 * t + 16 / 116)
	const [fx, fy, fz] = [f(x), f(y), f(z)]
	return [116 * fy - 16, 500 * (fx - fy), 200 * (fy - fz)]
}

/** deltaE is the CIE76 colour difference between two hex colours. */
function deltaE(a: string, b: string): number {
	const [l1, a1, b1] = lab(a)
	const [l2, a2, b2] = lab(b)
	return Math.hypot(l1 - l2, a1 - a2, b1 - b2)
}

/** chroma is the HCT chroma of one hex colour: below ~10 it reads as grey. */
function chroma(hex: string): number {
	const value = Number.parseInt(hex.replace('#', ''), 16)
	return Hct.fromInt(0xff000000 | value).chroma
}

/** hueDistance is the shortest HCT hue angle between two hex colours. */
function hueDistance(a: string, b: string): number {
	const toHue = (hex: string): number => {
		const value = Number.parseInt(hex.replace('#', ''), 16)
		return Hct.fromInt(0xff000000 | value).hue
	}
	const raw = Math.abs(toHue(a) - toHue(b))
	return Math.min(raw, 360 - raw)
}

/** MODES is light, then dark: the palette is generated twice from the seed. */
const MODES = [
	{ dark: false, name: 'light' },
	{ dark: true, name: 'dark' },
] as const

/** SEEDS is every seed the picker can produce, brand colour included. */
const SEEDS = [
	DEFAULT_SEED,
	...PRESETS.flatMap((preset) => (preset.seed ? [preset.seed] : [])),
]

/** checkContrast asserts one palette clears AA on every painted pair, for
 * both schemes: a brand instance is held to the same bar as a picked colour. */
function checkContrast(
	seed: string,
	dark: boolean,
	scheme: ThemeScheme = 'tonal',
	style: ThemeStyle = 'material',
): void {
	const tokens = generateTheme(seed, dark, scheme, style)
	const mode = `${dark ? 'dark' : 'light'} ${scheme} ${style}`
	for (const [background, text] of CONTENT_PAIRS) {
		const bg = tokens[background]
		const fg = tokens[text]
		expect(bg, `${background} missing for ${seed} ${mode}`).toBeTruthy()
		expect(fg, `${text} missing for ${seed} ${mode}`).toBeTruthy()
		const ratio = contrastRatio(bg ?? '', fg ?? '')
		expect(
			Number(ratio.toFixed(2)),
			`${seed} ${mode} ${background} on ${text} = ${ratio.toFixed(2)}:1`,
		).toBeGreaterThanOrEqual(MIN_CONTRAST_AA)
	}
}

describe('generateTheme', () => {
	it('is deterministic for one seed and mode', () => {
		for (const seed of SEEDS) {
			for (const { dark } of MODES) {
				const first = generateTheme(seed, dark)
				// Another seed in between: the generator keeps no state.
				generateTheme('#123456', !dark)
				expect(generateTheme(seed, dark)).toEqual(first)
				expect(generateTheme(seed, dark)).toEqual(first)
			}
		}
	})

	it('gives a different palette per seed and per mode', () => {
		const primaries = SEEDS.map(
			(seed) => generateTheme(seed, false)['--color-primary'],
		)
		expect(new Set(primaries).size).toBe(SEEDS.length)
		for (const seed of SEEDS) {
			const light = generateTheme(seed, false)
			const dark = generateTheme(seed, true)
			expect(dark['--color-base-100']).not.toBe(light['--color-base-100'])
			expect(dark['--color-primary']).not.toBe(light['--color-primary'])
		}
	})

	it('publishes every token the app paints with', () => {
		const tokens = generateTheme(DEFAULT_SEED, false)
		for (const name of [
			'--theme-seed',
			'--color-base-100',
			'--color-base-200',
			'--color-base-300',
			'--color-base-content',
			'--color-primary',
			'--color-primary-content',
			'--color-secondary',
			'--color-secondary-content',
			'--color-accent',
			'--color-accent-content',
			'--color-neutral',
			'--color-neutral-content',
			'--color-info',
			'--color-info-content',
			'--color-success',
			'--color-success-content',
			'--color-warning',
			'--color-warning-content',
			'--color-error',
			'--color-error-content',
			'--brand',
			'--brand-hover',
			'--brand-contrast',
			'--brand-soft',
			'--bg',
			'--surface',
			'--surface-sunken',
			'--line',
			'--line-strong',
			'--control-border',
			'--text',
			'--text-muted',
			'--text-faint',
			'--selection-ring',
			'--danger',
			'--danger-soft',
			'--success',
			'--shadow-card',
			'--aurora-accent',
			'--aurora-on-accent',
			'--aurora-glow',
			'--aurora-ink',
			'--aurora-ink-soft',
			'--aurora-surface',
			'--aurora-fill',
			'--aurora-fill-hover',
			'--aurora-edge',
			'--aurora-danger',
			'--aurora-success',
			'--aurora-on-success',
			'--aurora-switch-off',
			'--aurora-toast-bg',
		]) {
			expect(tokens[name], name).toBeTruthy()
		}
	})

	it('emits the same token names in both styles so switching leaves nothing stale', () => {
		for (const { dark } of MODES) {
			const material = generateTheme(DEFAULT_SEED, dark, 'tonal', 'material')
			const neutral = generateTheme(DEFAULT_SEED, dark, 'tonal', 'neutral')
			expect(Object.keys(neutral).sort()).toEqual(Object.keys(material).sort())
		}
	})

	it('keeps the seed for the picker, lowercased', () => {
		expect(generateTheme('#4E56D3', false)['--theme-seed']).toBe('#4e56d3')
	})

	it('clears WCAG AA for every preset, in light and dark, in both styles', () => {
		for (const seed of SEEDS) {
			for (const { dark } of MODES) {
				for (const scheme of SCHEMES) checkContrast(seed, dark, scheme)
				checkContrast(seed, dark, 'tonal', 'neutral')
			}
		}
	})

	it('keeps control boundaries at 3:1 and faint text at 6:1 in every preset', () => {
		const CONTROL_MIN = 3
		const FAINT_MIN = 6
		for (const preset of Object.values(BRAND_PRESET_SEEDS)) {
			for (const { dark } of MODES) {
				for (const [scheme, style] of [
					...SCHEMES.map((scheme) => [scheme, 'material'] as const),
					['tonal', 'neutral'] as const,
				]) {
					const tokens = generateTheme(preset, dark, scheme, style)
					const mode = `${preset} ${dark ? 'dark' : 'light'} ${scheme} ${style}`
					for (const surface of ['--surface', '--bg', '--surface-sunken']) {
						const border = contrastRatio(
							tokens['--control-border'] ?? '',
							tokens[surface] ?? '',
						)
						expect(
							Number(border.toFixed(2)),
							`${mode} control border on ${surface} = ${border.toFixed(2)}:1`,
						).toBeGreaterThanOrEqual(CONTROL_MIN)
						const faint = contrastRatio(
							tokens['--text-faint'] ?? '',
							tokens[surface] ?? '',
						)
						expect(
							Number(faint.toFixed(2)),
							`${mode} faint text on ${surface} = ${faint.toFixed(2)}:1`,
						).toBeGreaterThanOrEqual(FAINT_MIN)
					}
				}
			}
		}
	})

	it('keeps the focus ring at 3:1 against every surface in every preset', () => {
		// The focus outline of the fields and keys is --brand (app.css
		// :focus-visible, CopyField.svelte): a focus indicator is a control
		// boundary (WCAG 2.4.13, 1.4.11), so it clears the same 3:1 bar as
		// the borders, on every surface, in light and dark, in both styles.
		const RING_MIN = 3
		for (const preset of Object.values(BRAND_PRESET_SEEDS)) {
			for (const { dark } of MODES) {
				for (const [scheme, style] of [
					...SCHEMES.map((scheme) => [scheme, 'material'] as const),
					['tonal', 'neutral'] as const,
				]) {
					const tokens = generateTheme(preset, dark, scheme, style)
					const mode = `${preset} ${dark ? 'dark' : 'light'} ${scheme} ${style}`
					for (const surface of ['--surface', '--bg', '--surface-sunken']) {
						const ring = contrastRatio(
							tokens['--brand'] ?? '',
							tokens[surface] ?? '',
						)
						expect(
							Number(ring.toFixed(2)),
							`${mode} focus ring on ${surface} = ${ring.toFixed(2)}:1`,
						).toBeGreaterThanOrEqual(RING_MIN)
					}
				}
			}
		}
	})

	it('clears WCAG AA for any seed (property)', async () => {
		await fc.assert(
			fc.property(
				fc.integer({ min: 0, max: 0xffffff }),
				fc.boolean(),
				(value, dark) => {
					const seed = `#${value.toString(16).padStart(6, '0')}`
					for (const scheme of SCHEMES) checkContrast(seed, dark, scheme)
					checkContrast(seed, dark, 'tonal', 'neutral')
				},
			),
			{ numRuns: 200 },
		)
	})

	it('keeps the brand colour as the primary, close to the seed', () => {
		let fidelitySum = 0
		let tonalSum = 0
		for (const seed of BRAND_SEEDS) {
			// The hue is kept in both modes: a dark palette lightens the
			// accent on purpose, so only the distance in light mode is about
			// the colour itself.
			for (const { dark } of MODES) {
				const primary = generateTheme(seed, dark, 'fidelity')['--color-primary']
				expect(primary, `${seed} ${dark}`).toBeTruthy()
				// A near-grey seed has no hue to keep; a vivid one must.
				if (chroma(seed) > 10) {
					expect(
						hueDistance(seed, primary ?? ''),
						`${seed} ${dark}: ${primary} drifted off the brand hue`,
					).toBeLessThanOrEqual(BRAND_MAX_HUE)
				}
			}

			const light = generateTheme(seed, false, 'fidelity')['--color-primary']
			const tonal = generateTheme(seed, false, 'tonal')['--color-primary']
			const distance = deltaE(seed, light ?? '')
			expect(
				distance,
				`${seed}: fidelity primary ${light} is ${distance.toFixed(1)} ΔE from the brand`,
			).toBeLessThanOrEqual(BRAND_MAX_DELTA_E)
			// Never further from the brand than the tonal scheme, which is
			// what a colour the person picked goes through.
			expect(distance).toBeLessThanOrEqual(deltaE(seed, tonal ?? '') + 0.5)
			fidelitySum += distance
			tonalSum += deltaE(seed, tonal ?? '')
		}
		// And closer on average, on the whole set of vivid brand colours.
		expect(fidelitySum / BRAND_SEEDS.length).toBeLessThan(
			tonalSum / BRAND_SEEDS.length,
		)
	})

	it('keeps body text readable on the page and on cards (property)', async () => {
		await fc.assert(
			fc.property(
				fc.integer({ min: 0, max: 0xffffff }),
				fc.boolean(),
				(value, dark) => {
					const seed = `#${value.toString(16).padStart(6, '0')}`
					for (const style of ['material', 'neutral'] as const) {
						const tokens = generateTheme(seed, dark, 'tonal', style)
						for (const background of [
							'--bg',
							'--surface',
							'--surface-sunken',
						]) {
							expect(
								contrastRatio(tokens[background] ?? '', tokens['--text'] ?? ''),
								`${seed} ${background} ${style}`,
							).toBeGreaterThanOrEqual(MIN_CONTRAST_AA)
						}
					}
				},
			),
			{ numRuns: 100 },
		)
	})

	it('keeps neutral surfaces and text independent of the seed', () => {
		const accentKeys = new Set([
			'--theme-seed',
			'--color-primary',
			'--color-primary-content',
			'--color-accent',
			'--color-accent-content',
			'--color-info',
			'--color-info-content',
			'--brand',
			'--brand-hover',
			'--brand-contrast',
			'--brand-soft',
			'--selection-ring',
			'--aurora-accent',
			'--aurora-on-accent',
			'--aurora-glow',
		])
		for (const { dark } of MODES) {
			const first = generateTheme(DEFAULT_SEED, dark, 'tonal', 'neutral')
			for (const seed of SEEDS.slice(1)) {
				const other = generateTheme(seed, dark, 'tonal', 'neutral')
				for (const [key, value] of Object.entries(first)) {
					if (accentKeys.has(key)) continue
					expect(other[key], `${seed} ${dark ? 'dark' : 'light'} ${key}`).toBe(
						value,
					)
				}
				for (const key of accentKeys) {
					expect(other[key], `${seed} ${key}`).toBeTruthy()
				}
			}
		}
	})

	it('follows the seed in the neutral accent and picks its text by contrast', () => {
		const light = new Set<string>()
		const dark = new Set<string>()
		for (const seed of SEEDS) {
			const lightTokens = generateTheme(seed, false, 'tonal', 'neutral')
			const darkTokens = generateTheme(seed, true, 'tonal', 'neutral')
			light.add(lightTokens['--color-primary'] ?? '')
			dark.add(darkTokens['--color-primary'] ?? '')
			for (const tokens of [lightTokens, darkTokens]) {
				const accent = tokens['--color-primary'] ?? ''
				const content = tokens['--color-primary-content'] ?? ''
				expect(
					contrastRatio(accent, content),
					`${seed} on-accent text`,
				).toBeGreaterThanOrEqual(MIN_CONTRAST_AA)
				expect(tokens['--brand'], `${seed} brand is the accent`).toBe(accent)
				expect(tokens['--aurora-accent'], `${seed} aurora accent`).toBe(accent)
				expect(tokens['--selection-ring'], `${seed} selection ring`).toBe(
					accent,
				)
			}
		}
		expect(light.size, 'light accents differ per seed').toBe(SEEDS.length)
		expect(dark.size, 'dark accents differ per seed').toBe(SEEDS.length)
		// The terminal lime carries near-black text in both polarities; a dark
		// blue accent carries white text in dark mode.
		expect(
			generateTheme('#b4f23a', false, 'tonal', 'neutral')[
				'--color-primary-content'
			],
		).toBe('#111111')
		expect(
			generateTheme('#b4f23a', true, 'tonal', 'neutral')[
				'--color-primary-content'
			],
		).toBe('#111111')
		expect(
			generateTheme('#0b57d0', true, 'tonal', 'neutral')[
				'--color-primary-content'
			],
		).toBe('#ffffff')
	})
})
