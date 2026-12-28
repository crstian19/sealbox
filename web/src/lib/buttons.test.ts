// The interface takes its action controls from @crstian/aurora-ui, never from
// daisyUI: an aurora key carries the press, the spring and the feedback states,
// and it is themed through the --aurora-* tokens. daisyUI keeps the layout,
// cards, fields, inputs, alerts, badges and menus.
//
// This keeps the rule from rotting: it fails on any .svelte file under web/src
// that puts a daisyUI `btn*` class on something, or that falls back to a native
// <button> outside the icon-only exception.

import { readdirSync, readFileSync } from 'node:fs'
import { join, relative } from 'node:path'
import { describe, expect, it } from 'vite-plus/test'

/** SRC is the tree the interface is written in, from web/. */
const SRC = 'src'

/** CLASS_ATTR matches a class attribute or a class: directive. */
const CLASS_ATTR = /class(?::[\w-]+)?\s*=\s*"([^"]*)"|class:([\w-]+)/g

/** A daisyUI button class is `btn` or anything that starts with `btn-`. */
function isDaisyButton(token: string): boolean {
	return token === 'btn' || token.startsWith('btn-')
}

/**
 * NATIVE_BUTTONS_ALLOWLIST maps each file allowed to hold a native `<button>` to
 * the exact number of tags it holds. aurora has no icon-only key, so these
 * icon-only controls stay plain. The count is pinned:
 * a new native button in an allowed file fails too.
 */
const NATIVE_BUTTONS_ALLOWLIST: Record<string, number> = {
	'src/lib/Attach.svelte': 1, // remove a file from the list
	'src/lib/ThemePicker.svelte': 2, // open the picker, pick a preset
	'src/lib/ThemeToggle.svelte': 1, // switch between light and dark
}

/** NATIVE_BUTTON matches the opening tag of a native button component. */
const NATIVE_BUTTON = /<button\b/g

/** nativeButtonsIn counts the native `<button>` tags of one file. */
function nativeButtonsIn(path: string): number {
	return [...readFileSync(path, 'utf8').matchAll(NATIVE_BUTTON)].length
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

	it('uses an aurora-ui key for every button outside the recorded icon-only exception', () => {
		const files = svelteFiles(SRC)
		expect(files.length).toBeGreaterThan(10)

		const offenders: string[] = []
		for (const file of files) {
			const name = relative('.', file)
			const found = nativeButtonsIn(file)
			const allowed = NATIVE_BUTTONS_ALLOWLIST[name] ?? 0

			if (found === allowed) continue
			if (allowed === 0) {
				offenders.push(
					`${name}: ${found} native <button>, expected an aurora-ui key`,
				)
				continue
			}
			offenders.push(
				`${name}: ${found} native <button>, expected ${allowed} (the icon-only exception is pinned per file)`,
			)
		}

		expect(
			offenders,
			'use an aurora-ui key: ActionButton (or #lib/ActionKey.svelte), ProgressButton for work with progress, CopyButton for copy, HoldToConfirm or ConfirmSheet for a destructive action, and a link with class="cta" for navigation. A native <button> is only allowed for an icon-only control aurora cannot render: add the file to NATIVE_BUTTONS_ALLOWLIST in src/lib/buttons.test.ts only with the reason next to it.',
		).toEqual([])
	})
})
