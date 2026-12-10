// The interface takes its action controls from @crstian/aurora-ui, never from
// daisyUI: an aurora key carries the press, the spring and the feedback states,
// and it is themed through the --aurora-* tokens. daisyUI keeps the layout,
// cards, fields, inputs, alerts, badges and menus.
//
// This keeps the rule from rotting: it fails on any .svelte file under web/src
// that puts a daisyUI `btn*` class on something.

import { readdirSync, readFileSync } from 'node:fs'
import { join, relative } from 'node:path'
import { describe, expect, it } from 'vitest'

/** SRC is the tree the interface is written in, from web/. */
const SRC = 'src'

/** CLASS_ATTR matches a class attribute or a class: directive. */
const CLASS_ATTR = /class(?::[\w-]+)?\s*=\s*"([^"]*)"|class:([\w-]+)/g

/** A daisyUI button class is `btn` or anything that starts with `btn-`. */
function isDaisyButton(token: string): boolean {
	return token === 'btn' || token.startsWith('btn-')
}

/** svelteFiles lists every .svelte file under dir, recursively. */
function svelteFiles(dir: string): string[] {
	return readdirSync(dir, { withFileTypes: true }).flatMap((entry) => {
		const path = join(dir, entry.name)
		if (entry.isDirectory()) return svelteFiles(path)
		return entry.name.endsWith('.svelte') ? [path] : []
	})
}

/** daisyButtonsIn returns the offending classes of one file, with the line. */
function daisyButtonsIn(path: string): string[] {
	const source = readFileSync(path, 'utf8')
	const found: string[] = []
	for (const line of source.split('\n')) {
		for (const match of line.matchAll(CLASS_ATTR)) {
			const value = match[1] ?? match[2] ?? ''
			for (const token of value.split(/\s+/)) {
				if (token && isDaisyButton(token)) {
					found.push(`${match[0].trim()} (line: ${line.trim()})`)
				}
			}
		}
	}
	return found
}

describe('buttons', () => {
	it('never styles an action with the daisyUI btn class', () => {
		const files = svelteFiles(SRC)
		expect(files.length).toBeGreaterThan(10)

		const offenders: string[] = []
		for (const file of files) {
			for (const found of daisyButtonsIn(file)) {
				offenders.push(`${relative('.', file)}: ${found}`)
			}
		}

		expect(
			offenders,
			'use an aurora key instead: ActionButton (or #lib/ActionKey.svelte), ProgressButton for work with progress, CopyButton for copy, HoldToConfirm or ConfirmSheet for a destructive action. A navigation stays a link (class="cta").',
		).toEqual([])
	})
})
