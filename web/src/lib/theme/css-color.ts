// Parse the CSS colour syntaxes the instance brand colour arrives in
// (a mounted brand stylesheet writes `--brand: oklch(...)`) into the
// #rrggbb form the Material seed wants. Anything else returns null and the
// caller keeps its fallback: an unparsable brand colour must never break
// the palette, only fall back to the default seed.

/** Rgb is three 0-255 channels. */
export interface Rgb {
	r: number
	g: number
	b: number
}

/** parseCssColor turns a CSS colour into rgb, or null when unsupported. */
export function parseCssColor(value: string): Rgb | null {
	const text = value.trim().toLowerCase()
	if (!text) return null
	if (text.startsWith('#')) return parseHex(text)
	const open = text.indexOf('(')
	if (open < 0 || !text.endsWith(')')) return null
	const name = text.slice(0, open).trim()
	const args = text.slice(open + 1, -1)
	switch (name) {
		case 'rgb':
		case 'rgba':
			return parseRgb(args)
		case 'oklch':
			return parseOklch(args)
		default:
			return null
	}
}

/** hexFromRgb renders rgb as #rrggbb. */
export function hexFromRgb({ r, g, b }: Rgb): string {
	const part = (n: number) =>
		Math.max(0, Math.min(255, Math.round(n)))
			.toString(16)
			.padStart(2, '0')
	return `#${part(r)}${part(g)}${part(b)}`
}

/** parseCssHex is parseCssColor restricted to the hex form the app stores. */
export function parseCssHex(value: string): string | null {
	const rgb = parseCssColor(value)
	return rgb ? hexFromRgb(rgb) : null
}

function parseHex(text: string): Rgb | null {
	const digits = text.slice(1)
	if (!/^[0-9a-f]+$/.test(digits)) return null
	if (digits.length === 3 || digits.length === 4) {
		const [r, g, b] = [digits[0], digits[1], digits[2]]
		if (!r || !g || !b) return null
		return {
			r: Number.parseInt(r + r, 16),
			g: Number.parseInt(g + g, 16),
			b: Number.parseInt(b + b, 16),
		}
	}
	if (digits.length === 6 || digits.length === 8) {
		return {
			r: Number.parseInt(digits.slice(0, 2), 16),
			g: Number.parseInt(digits.slice(2, 4), 16),
			b: Number.parseInt(digits.slice(4, 6), 16),
		}
	}
	return null
}

/** parseRgb reads `r, g, b` or `r g b`, ignoring an alpha channel. */
function parseRgb(args: string): Rgb | null {
	const parts = args.includes(',')
		? args.split(',')
		: (args.split('/')[0]?.trim().split(/\s+/) ?? [])
	const channels = parts.slice(0, 3).map((part) => {
		const text = part.trim()
		const percent = text.endsWith('%')
		const n = Number.parseFloat(text)
		if (!Number.isFinite(n)) return Number.NaN
		return percent ? (n / 100) * 255 : n
	})
	const [r, g, b] = channels
	if (r === undefined || g === undefined || b === undefined) return null
	if (!Number.isFinite(r) || !Number.isFinite(g) || !Number.isFinite(b))
		return null
	return { r, g, b }
}

/** parseOklch reads `L C H(/ A)` and converts to sRGB through oklab. */
function parseOklch(args: string): Rgb | null {
	const [channels] = args.split('/')
	const parts = (channels ?? '').trim().split(/\s+/)
	const [lightnessText, chromaText, hueText = '0'] = parts
	if (lightnessText === undefined || chromaText === undefined) return null
	const lightness = parseNumber(lightnessText, 1)
	const chroma = parseNumber(chromaText, 0.4)
	const hue = parseNumber(hueText, 360)
	if (lightness === null || chroma === null || hue === null) return null

	const radians = (hue * Math.PI) / 180
	const a = chroma * Math.cos(radians)
	const b = chroma * Math.sin(radians)

	const l = (lightness + 0.3963377774 * a + 0.2158037573 * b) ** 3
	const m = (lightness - 0.1055613458 * a - 0.0638541728 * b) ** 3
	const s = (lightness - 0.0894841775 * a - 1.291485548 * b) ** 3

	return {
		r: gamma(4.0767416621 * l - 3.3077115913 * m + 0.2309699292 * s),
		g: gamma(-1.2684380046 * l + 2.6097574011 * m - 0.3413193965 * s),
		b: gamma(-0.0041960863 * l - 0.7034186147 * m + 1.707614701 * s),
	}
}

/** parseNumber reads a plain or percentage channel; percentScale maps 100% . */
function parseNumber(text: string, percentScale: number): number | null {
	const value = text.trim()
	if (!value) return null
	const percent = value.endsWith('%')
	const n = Number.parseFloat(value)
	if (!Number.isFinite(n)) return null
	return percent ? (n / 100) * percentScale : n
}

/** gamma converts one linear sRGB channel to the 0-255 sRGB channel. */
function gamma(linear: number): number {
	const v =
		linear <= 0.0031308 ? 12.92 * linear : 1.055 * linear ** (1 / 2.4) - 0.055
	return Math.max(0, Math.min(255, v * 255))
}
