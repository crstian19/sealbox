import { readdirSync, readFileSync } from 'node:fs'
import { join } from 'node:path'
import { fileURLToPath } from 'node:url'
import { describe, expect, it } from 'vitest'

/**
 * Every button in this UI is an aurora key: ActionButton for a step with a
 * saving state, ProgressButton when there is progress to show (create,
 * upload, send), CopyButton for copy, ConfirmSheet or HoldToConfirm for a
 * destructive action. daisyUI keeps the layout, the cards, the fields, the
 * alerts and the badges, so its `btn` class is banned: it paints a button
 * that ignores the aurora motion and the --aurora-* tokens.
 *
 * The check walks the sources instead of a component tree, so a new page
 * cannot bring the class back without failing here.
 */

const SRC = fileURLToPath(new URL('..', import.meta.url))
/** The daisyUI button class, its variants, as a whole token. */
const DAISY_BUTTON = /(?<![\w-])btn(-[a-z0-9]+)?(?![\w-])/
const CHECKED = /\.(svelte|css)$/

function sources(dir: string): string[] {
	return readdirSync(dir, { withFileTypes: true }).flatMap((entry) => {
		const path = join(dir, entry.name)
		if (entry.isDirectory()) return sources(path)
		return CHECKED.test(entry.name) ? [path] : []
	})
}

describe('buttons', () => {
	const files = sources(SRC)

	it('checks the app sources', () => {
		expect(files.length).toBeGreaterThan(10)
	})

	it('never uses the daisyUI button class', () => {
		const offenders = files.flatMap((file) => {
			const source = readFileSync(file, 'utf8')
			return DAISY_BUTTON.test(source)
				? [`${file.replace(`${SRC}/`, '')}: ${source.match(DAISY_BUTTON)?.[0]}`]
				: []
		})
		expect(
			offenders,
			'Buttons are aurora keys, not daisyUI ones: use ActionButton for a step with a saving state, ProgressButton when there is progress (create, upload, send), CopyButton to copy, HoldToConfirm or ConfirmSheet to destroy. A link that acts like a button stays a link with .link-action.',
		).toEqual([])
	})
})
