import fc from 'fast-check'
import { describe, expect, it } from 'vitest'
import { contrastRatio, MIN_CONTRAST_AA } from './contrast'
import { DEFAULT_SEED, PRESETS } from './presets'
import { CONTENT_PAIRS, generateTheme } from './scheme'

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

/** checkContrast asserts one palette clears AA on every painted pair. */
function checkContrast(seed: string, dark: boolean): void {
	const tokens = generateTheme(seed, dark)
	const mode = dark ? 'dark' : 'light'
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
			'--text',
			'--text-muted',
			'--text-faint',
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

	it('keeps the seed for the picker, lowercased', () => {
		expect(generateTheme('#4E56D3', false)['--theme-seed']).toBe('#4e56d3')
	})

	it('clears WCAG AA for every preset, in light and dark', () => {
		for (const seed of SEEDS) {
			for (const { dark } of MODES) checkContrast(seed, dark)
		}
	})

	it('clears WCAG AA for any seed (property)', () => {
		fc.assert(
			fc.property(
				fc.integer({ min: 0, max: 0xffffff }),
				fc.boolean(),
				(value, dark) => {
					const seed = `#${value.toString(16).padStart(6, '0')}`
					checkContrast(seed, dark)
				},
			),
			{ numRuns: 200 },
		)
	})

	it('keeps body text readable on the page and on cards (property)', () => {
		fc.assert(
			fc.property(
				fc.integer({ min: 0, max: 0xffffff }),
				fc.boolean(),
				(value, dark) => {
					const seed = `#${value.toString(16).padStart(6, '0')}`
					const tokens = generateTheme(seed, dark)
					for (const background of ['--bg', '--surface', '--surface-sunken']) {
						expect(
							contrastRatio(tokens[background] ?? '', tokens['--text'] ?? ''),
							`${seed} ${background}`,
						).toBeGreaterThanOrEqual(MIN_CONTRAST_AA)
					}
				},
			),
			{ numRuns: 100 },
		)
	})
})
