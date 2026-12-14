/**
 * Vitest tests for the sink decision helpers (spec §3.6 "Where decrypted
 * files go"): the reveal page refuses large files before spending a view when
 * the browser has no File System Access API.
 */

import { describe, expect, it } from 'vitest'
import { blobSize } from './crypto/stream'
import {
	canReveal,
	IN_MEMORY_BUDGET,
	pickSink,
	saveDecrypted,
} from './downloads'

const BUDGET = IN_MEMORY_BUDGET // 64 MiB
const MiB = 1024 * 1024

describe('saveDecrypted', () => {
	it('picks the sink from the padded size, not the plaintext (W8)', async () => {
		// Just under the budget in plaintext: its padded blob is over it, so
		// a browser without the File System Access API must refuse before the
		// decrypt runs instead of building an over-budget Blob.
		const plain = BUDGET - 1000
		expect(blobSize(plain)).toBeGreaterThan(BUDGET)
		let decrypted = false
		// The fake decrypt stream is never read: the sink refuses first.
		const fake = async (): Promise<AsyncIterable<Uint8Array>> => {
			decrypted = true
			return [new Uint8Array(4)] as unknown as AsyncIterable<Uint8Array>
		}
		const ok = await saveDecrypted('big.bin', plain, fake)
		expect(ok).toBe(false)
		expect(decrypted).toBe(false)
	})
})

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
