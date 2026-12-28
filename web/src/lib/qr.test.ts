/**
 * The QR code the pages draw is only useful if a camera can read it back.
 * These tests do the reader's job: they take the module matrix, paint it, and
 * decode the picture with jsQR (a reader, dev-only, never shipped). One known
 * vector pins the encoder itself, so an upgrade that changed the matrix or the
 * code version cannot slip through as "still decodes".
 */

import jsQR from 'jsqr'
import { describe, expect, it } from 'vite-plus/test'
import { MARGIN, qrGeometry, qrModules } from './qr'

/** rows turns a picture of the matrix into booleans: '1' is dark. */
function rows(...picture: string[]): boolean[][] {
	return picture.map((row) => [...row].map((cell) => cell === '1'))
}

/**
 * raster paints the matrix, quiet zone included, on a white canvas: white is
 * 255 in every channel, dark is 0. rg is what a camera would see.
 */
function raster(
	matrix: boolean[][],
	scale = 4,
): { data: Uint8ClampedArray; size: number } {
	const modules = matrix.length + MARGIN * 2
	const size = modules * scale
	const data = new Uint8ClampedArray(size * size * 4)
	for (let y = 0; y < size; y++) {
		for (let x = 0; x < size; x++) {
			const dark =
				matrix[Math.floor(y / scale) - MARGIN]?.[
					Math.floor(x / scale) - MARGIN
				] === true
			const value = dark ? 0 : 255
			const i = (y * size + x) * 4
			data[i] = value
			data[i + 1] = value
			data[i + 2] = value
			data[i + 3] = 255
		}
	}
	return { data, size }
}

/** decode reads the matrix back the way a phone camera would. */
function decode(matrix: boolean[][]): string | null {
	const { data, size } = raster(matrix)
	return (
		jsQR(data, size, size, { inversionAttempts: 'dontInvert' })?.data ?? null
	)
}

describe('qr code', () => {
	it('encodes the pinned vector for a short string', () => {
		// Version 1, error correction M: 21 modules. The picture is the
		// encoder's own output, captured once and frozen here.
		expect(qrModules('sealbox')).toEqual(
			rows(
				'111111100100001111111',
				'100000100011001000001',
				'101110101101001011101',
				'101110101101001011101',
				'101110101110101011101',
				'100000101101001000001',
				'111111101010101111111',
				'000000001100000000000',
				'101111100101001111100',
				'010001010011111101101',
				'110000101010101101110',
				'000010001011111101111',
				'101110110010100110000',
				'000000001100100010111',
				'111111100101010001110',
				'100000101000000011111',
				'101110101011010010010',
				'101110101101111111000',
				'101110101000101000100',
				'100000100101111111100',
				'111111101010100100010',
			),
		)
	})

	it('decodes a share link back to the same characters', () => {
		const link = `https://sealbox.example/s/abcdefghijklmnopqrstuv#1.${'A'.repeat(43)}`
		expect(decode(qrModules(link))).toBe(link)
	})

	it('decodes a link with the characters an encoder escape can spoil', () => {
		for (const link of [
			'https://sealbox.example/s/abcdefghijklmnopqrstuv#1.Keep_this-and.that',
			'http://127.0.0.1:18591/s/zyxwvutsrqponmlkjihgfe#1.Bn9_dA-x7Q',
			'https://sealbox.example/r/abcdefghijklmnopqrstuv#2.ab+cd/ef=gh&ij?kl',
		]) {
			expect(decode(qrModules(link)), link).toBe(link)
		}
	})

	it('draws exactly the dark modules, as maximal runs, inside the quiet zone', () => {
		const link = `https://sealbox.example/s/abcdefghijklmnopqrstuv#1.${'A'.repeat(43)}`
		const matrix = qrModules(link)
		const geometry = qrGeometry(link)

		expect(geometry.size).toBe(matrix.length)
		expect(geometry.dim).toBe(matrix.length + MARGIN * 2)

		// Rebuild the picture the component draws and compare it with the
		// matrix, so a run that is one module wide, offset or overlapping
		// cannot pass as "close enough".
		const drawn = Array.from({ length: geometry.dim }, () =>
			Array.from({ length: geometry.dim }, () => false),
		)
		for (const run of geometry.runs) {
			expect(run.w).toBeGreaterThan(0)
			const row = drawn[run.y]
			expect(row, `run outside the square at y=${run.y}`).toBeDefined()
			if (!row) continue
			for (let i = 0; i < run.w; i++) {
				expect(row[run.x + i], `overlap at ${run.x},${run.y}`).toBe(false)
				row[run.x + i] = true
			}
			// A run stops where the next module is light: the rectangles stay
			// as few as possible.
			expect(row[run.x + run.w] ?? false).toBe(false)
		}
		for (let y = 0; y < matrix.length; y++) {
			for (let x = 0; x < matrix.length; x++) {
				expect(drawn[y + MARGIN]?.[x + MARGIN], `module ${x},${y}`).toBe(
					matrix[y]?.[x],
				)
			}
		}

		// The quiet zone stays empty on all four sides: a reader needs it.
		const all = geometry.runs.flatMap((run) =>
			Array.from({ length: run.w }, (_, i) => ({ x: run.x + i, y: run.y })),
		)
		for (const { x, y } of all) {
			expect(
				x >= MARGIN &&
					y >= MARGIN &&
					x < geometry.dim - MARGIN &&
					y < geometry.dim - MARGIN,
			).toBe(true)
		}
	})
})
