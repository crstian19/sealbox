/**
 * Vitest tests for the pure file-attachment helpers (spec §9 limits, §3.4
 * manifest, §3.6 sanitisation).
 *
 * No DOM: everything here runs in Node. The download save logic is tested
 * separately in the browser e2e suite.
 */

import { describe, expect, it } from 'vite-plus/test'

import { checkLimits, formatBytes, planFiles, sanitiseFileName } from './files'
import type { Limits } from './sealbox'

// ── Fixtures ─────────────────────────────────────────────────────────────────

const LIMITS: Limits = {
	max_text_bytes: 65536,
	max_file_bytes: 100 * 1024 * 1024, // 100 MiB
	max_upload_bytes: 128 * 1024 * 1024, // 128 MiB
	max_files: 10,
}

/** A minimal File-like object for testing (no DOM needed). */
function mockFile(name: string, size: number): File {
	return { name, size, type: '', lastModified: 0 } as File
}

// ── checkLimits ──────────────────────────────────────────────────────────────

describe('checkLimits', () => {
	it('accepts files within all limits', () => {
		const files = [
			{
				file: mockFile('a.txt', 1024),
				fileId: 'x'.repeat(22),
				paddedSize: 288,
			},
			{
				file: mockFile('b.txt', 2048),
				fileId: 'y'.repeat(22),
				paddedSize: 288,
			},
		]
		expect(checkLimits(files, LIMITS)).toBeNull()
	})

	it('rejects every file when files are off (max_files 0)', () => {
		const files = [
			{
				file: mockFile('a.txt', 10),
				fileId: 'x'.repeat(22),
				paddedSize: 288,
			},
		]
		const err = checkLimits(files, { ...LIMITS, max_files: 0 })
		expect(err).not.toBeNull()
		expect(err?.kind).toBe('too_many')
		expect(checkLimits([], { ...LIMITS, max_files: 0 })).toBeNull()
	})

	it('rejects too many files', () => {
		const files = Array.from({ length: 11 }, (_, i) => ({
			file: mockFile(`f${i}.txt`, 100),
			fileId: 'x'.repeat(22),
			paddedSize: 288,
		}))
		const err = checkLimits(files, LIMITS)
		expect(err).not.toBeNull()
		expect(err?.kind).toBe('too_many')
	})

	it('rejects a file over the per-file limit', () => {
		const files = [
			{
				file: mockFile('big.bin', 200 * 1024 * 1024),
				fileId: 'x'.repeat(22),
				paddedSize: 288,
			},
		]
		const err = checkLimits(files, LIMITS)
		expect(err).not.toBeNull()
		expect(err?.kind).toBe('too_big')
	})

	it('rejects when the total padded size exceeds the upload limit', () => {
		// 10 files × 20 MiB plaintext each → padded sizes well over 128 MiB.
		const files = Array.from({ length: 10 }, (_, i) => ({
			file: mockFile(`f${i}.bin`, 20 * 1024 * 1024),
			fileId: `id${i}`.padEnd(22, 'x'),
			paddedSize: 20 * 1024 * 1024 + 300,
		}))
		const err = checkLimits(files, LIMITS)
		expect(err).not.toBeNull()
		expect(err?.kind).toBe('total_too_big')
	})

	it('accepts an empty list', () => {
		expect(checkLimits([], LIMITS)).toBeNull()
	})
})

// ── planFiles ────────────────────────────────────────────────────────────────

describe('planFiles', () => {
	it('assigns a 22-char b64u file id and a padded size', () => {
		const files = [mockFile('doc.pdf', 5000)]
		const planned = planFiles(files)
		expect(planned).toHaveLength(1)
		expect(planned[0]?.fileId).toMatch(/^[A-Za-z0-9_-]{22}$/)
		// blobSize(5000) = 16 + paddedLen(5000) + 16*1 = 16 + 8192 + 16 = 8224
		// blobSize(5000) = 16 + paddedLen(5000) + 16*1 = 16 + 5120 + 16 = 5152
		expect(planned[0]?.paddedSize).toBe(5152)
	})

	it('assigns distinct ids to distinct files', () => {
		const planned = planFiles([mockFile('a', 10), mockFile('b', 10)])
		expect(planned[0]?.fileId).not.toBe(planned[1]?.fileId)
	})
})

// ── sanitiseFileName ─────────────────────────────────────────────────────────

describe('sanitiseFileName', () => {
	it('strips path separators', () => {
		expect(sanitiseFileName('../../etc/passwd')).toBe('passwd')
		expect(sanitiseFileName('C:\\Users\\name\\doc.txt')).toBe('doc.txt')
	})

	it('strips control characters', () => {
		expect(sanitiseFileName('doc\u0000.txt')).toBe('doc.txt')
		expect(sanitiseFileName('na\u001fme')).toBe('name')
	})

	it('truncates to 255 bytes without splitting a code point', () => {
		// 300 ASCII chars → truncated to 255.
		const long = 'a'.repeat(300)
		expect(sanitiseFileName(long)).toHaveLength(255)
		// A multi-byte char near the boundary is not split.
		const mixed = 'é'.repeat(200) // 400 bytes UTF-8
		const result = sanitiseFileName(mixed)
		const bytes = new TextEncoder().encode(result).length
		expect(bytes).toBeLessThanOrEqual(255)
	})

	it('returns an empty string for an empty name', () => {
		expect(sanitiseFileName('')).toBe('')
	})
})

// ── formatBytes ─────────────────────────────────────────────────────────────

describe('formatBytes', () => {
	const cases: [n: number, want: string][] = [
		[0, '0 B'],
		[1023, '1023 B'],
		[1024, '1 KiB'],
		[1536, '2 KiB'],
		[1024 * 1024 - 1, '1024 KiB'],
		[1024 * 1024, '1 MiB'],
		[100 * 1024 * 1024, '100 MiB'],
	]

	for (const [n, want] of cases) {
		it(`${n} bytes is ${want}`, () => {
			expect(formatBytes(n)).toBe(want)
		})
	}
})
