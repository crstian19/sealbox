// The QR code for a share link, encoded here in the browser.
//
// A link is 90 characters or more and a phone camera is the shortest path
// between two screens, so the created and the request pages offer the code on
// demand. The encoder (uqr, pinned, no dependencies) only produces the module
// matrix: the pages draw it as an SVG themselves, which keeps the strict CSP
// happy (no inline style, no remote image, no third-party script) and keeps
// the link out of any request but this page's own.

import { encode } from 'uqr'

/**
 * MARGIN is the quiet zone around the modules, in modules. Four is what the
 * standard asks for and what lets a reader find the three position squares
 * against a card background.
 */
export const MARGIN = 4

/** One rectangle of dark modules on a single row, in module coordinates. */
export interface QrRun {
	x: number
	y: number
	w: number
}

/** What the component draws: the square, its quiet zone and the dark runs. */
export interface QrGeometry {
	/** Side of the whole square, in modules, quiet zone included. */
	dim: number
	/** Side of the code itself, in modules, without the quiet zone. */
	size: number
	/** Contiguous dark modules, one rectangle each, already offset by MARGIN. */
	runs: QrRun[]
}

/**
 * qrModules encodes text into the module matrix: true is dark, false is light.
 * The result carries no quiet zone, so qrGeometry adds the only one.
 *
 * Error correction M repairs about 15% of the code, which covers a phone held
 * at an angle in front of a screen, and keeps a share link at 41 modules.
 */
export function qrModules(text: string): boolean[][] {
	return encode(text, { ecc: 'M', border: 0 }).data
}

/**
 * qrGeometry turns the matrix into the rectangles the page draws. A row of
 * adjacent dark modules becomes one rectangle, so a 41-module code needs a few
 * hundred elements instead of thousands.
 */
export function qrGeometry(text: string): QrGeometry {
	const matrix = qrModules(text)
	const size = matrix.length
	const runs: QrRun[] = []
	for (let y = 0; y < size; y++) {
		const row = matrix[y] ?? []
		let x = 0
		while (x < row.length) {
			if (!row[x]) {
				x++
				continue
			}
			let w = 1
			while (row[x + w]) w++
			runs.push({ x: x + MARGIN, y: y + MARGIN, w })
			x += w
		}
	}
	return { dim: size + MARGIN * 2, size, runs }
}
