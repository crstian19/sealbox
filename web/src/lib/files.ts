// Pure file-attachment helpers for the create page (spec §9 limits, §3.4
// manifest). No DOM: everything here is testable in Vitest.

import { blobSize } from './crypto/stream'
import type { Limits } from './sealbox'

/** One file the user picked, before it becomes a FileInput. */
export interface PickedFile {
	file: File
	/** 16-byte file id, b64u. */
	fileId: string
	/** Padded blob size the server will declare (§3.6). */
	paddedSize: number
}

/** Why a file cannot be attached (spec §9). */
export type LimitError =
	| { kind: 'too_many'; count: number }
	| { kind: 'too_big'; size: number; max: number }
	| { kind: 'total_too_big'; total: number; max: number }

/**
 * checkLimits validates a list of picked files against the server limits.
 * Returns the first violation, or null when every file fits.
 *
 * Order: count first (cheap), then per-file size, then the total padded
 * upload size. The server enforces the same three (§9), so a file that
 * passes here will be accepted at reserve.
 */
export function checkLimits(
	files: PickedFile[],
	limits: Limits,
): LimitError | null {
	if (files.length > limits.max_files) {
		return { kind: 'too_many', count: files.length }
	}
	let total = 0
	for (const f of files) {
		if (f.file.size > limits.max_file_bytes) {
			return { kind: 'too_big', size: f.file.size, max: limits.max_file_bytes }
		}
		total += f.paddedSize
	}
	if (total > limits.max_upload_bytes) {
		return { kind: 'total_too_big', total, max: limits.max_upload_bytes }
	}
	return null
}

/**
 * planFiles assigns a fresh file id and the padded blob size to every picked
 * file. The id is 16 random bytes (spec §2), fresh per encryption attempt.
 *
 * Throws a RangeError when a file is too large for blobSize to handle.
 */
export function planFiles(files: File[]): PickedFile[] {
	return files.map((file) => {
		const fileId = encodeFileId(crypto.getRandomValues(new Uint8Array(16)))
		const paddedSize = blobSize(file.size)
		return { file, fileId, paddedSize }
	})
}

/** encodeFileId base64url-encodes 16 random bytes without padding. */
function encodeFileId(bytes: Uint8Array): string {
	// b64u without padding: 22 chars for 16 bytes.
	const b64 = btoa(String.fromCharCode(...bytes))
	return b64.replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '')
}

/**
 * sanitiseFileName strips path separators, control characters and collapses
 * the name to at most 255 bytes (spec §3.6: "sanitised (no path separators,
 * control characters or names over 255 bytes)").
 */
export function sanitiseFileName(name: string): string {
	// Drop any path component: only the last segment survives.
	const base = name.split(/[/\\]/).pop() ?? ''
	// Strip control characters (C0, C1, DEL).
	// biome-ignore lint/suspicious/noControlCharactersInRegex: sanitising file names must strip control chars (spec §3.6)
	const cleaned = base.replace(/[\u0000-\u001f\u007f-\u009f]/g, '')
	// Truncate to 255 bytes of UTF-8 without splitting a code point.
	const encoder = new TextEncoder()
	if (encoder.encode(cleaned).length <= 255) return cleaned
	let out = ''
	let len = 0
	for (const ch of cleaned) {
		const chLen = encoder.encode(ch).length
		if (len + chLen > 255) break
		out += ch
		len += chLen
	}
	return out
}

/** formatBytes renders a byte count with the unit the pages show it with. */
export function formatBytes(n: number): string {
	if (n < 1024) return `${n} B`
	if (n < 1024 * 1024) return `${Math.round(n / 1024)} KiB`
	return `${Math.round(n / (1024 * 1024))} MiB`
}

/**
 * readFileBytes reads a File into a Uint8Array. It throws when the read
 * fails (permission, I/O), which the caller reports as a failed create.
 */
export async function readFileBytes(file: File): Promise<Uint8Array> {
	try {
		const buf = await file.arrayBuffer()
		return new Uint8Array(buf)
	} catch {
		throw new Error('file read failed')
	}
}
