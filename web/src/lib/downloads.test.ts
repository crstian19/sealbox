/**
 * Vitest tests for the sink decision helpers (spec §3.6 "Where decrypted
 * files go"): the reveal page refuses large files before spending a view when
 * the browser has no File System Access API.
 */

import { describe, expect, it } from 'vitest'

import { canReveal, IN_MEMORY_BUDGET, pickSink } from './downloads'

const BUDGET = IN_MEMORY_BUDGET // 64 MiB
const MiB = 1024 * 1024

describe('pickSink', () => {
	it('picks a Blob at or below the in-memory budget', () => {
		expect(pickSink(0, BUDGET, false)).toBe('blob')
		expect(pickSink(BUDGET, BUDGET, false)).toBe('blob')
		expect(pickSink(BUDGET, BUDGET, true)).toBe('blob')
	})

	it('picks the file system above the budget when the API exists', () => {
		expect(pickSink(BUDGET + 1, BUDGET, true)).toBe('file-system')
		expect(pickSink(500 * MiB, BUDGET, true)).toBe('file-system')
	})

	it('refuses above the budget without the API', () => {
		expect(pickSink(BUDGET + 1, BUDGET, false)).toBe('none')
		expect(pickSink(500 * MiB, BUDGET, false)).toBe('none')
	})
})

describe('canReveal', () => {
	it('allows small totals everywhere', () => {
		expect(canReveal(0, BUDGET, false)).toBe(true)
		expect(canReveal(BUDGET, BUDGET, false)).toBe(true)
	})

	it('allows large totals with the File System Access API', () => {
		expect(canReveal(BUDGET + 1, BUDGET, true)).toBe(true)
	})

	it('refuses large totals without the API, before spending a view', () => {
		expect(canReveal(BUDGET + 1, BUDGET, false)).toBe(false)
		expect(canReveal(1024 * MiB, BUDGET, false)).toBe(false)
	})

	it('follows pickSink exactly (none ⇔ cannot reveal)', () => {
		const totals = [0, BUDGET - 1, BUDGET, BUDGET + 1, 100 * MiB]
		for (const total of totals) {
			for (const fsa of [true, false]) {
				expect(canReveal(total, BUDGET, fsa)).toBe(
					pickSink(total, BUDGET, fsa) !== 'none',
				)
			}
		}
	})
})
