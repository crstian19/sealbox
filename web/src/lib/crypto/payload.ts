// Payload marshalling / unmarshalling (spec §3.4).

import { decode as b64uDecode } from './b64u'

// ── Types ────────────────────────────────────────────────────────────────────

/** Payload kind (spec §3.4). */
export type Kind = 'text' | 'files'

/** Single file entry in a files payload (spec §3.4). */
export interface FileEntry {
	/** base64url-encoded 16-byte id */
	id: string
	/** non-empty display name */
	name: string
	/** MIME type (or empty) */
	type: string
	/** byte size, >= 0 */
	size: number
}

/** Decrypted manifest (spec §3.4). */
export interface Payload {
	kind: Kind
	text?: string
	files?: FileEntry[]
}

// ── Error sentinels ──────────────────────────────────────────────────────────

/** Returned when a payload has an unknown kind (§3.4). */
export const ErrUnknownKind = new Error('suite1: unknown payload kind')

/** Returned when a payload violates a structural rule (§3.4). */
export const ErrInvalidPayload = new Error('suite1: invalid payload')

// ── Constants ────────────────────────────────────────────────────────────────

const ID_SIZE = 16

const KNOWN_PAYLOAD_KEYS: Record<string, true> = {
	kind: true,
	text: true,
	files: true,
}
const KNOWN_FILE_KEYS: Record<string, true> = {
	id: true,
	name: true,
	type: true,
	size: true,
}

// ── Helper: JSON-string escape (matches Go's json.Marshal string escaping) ──

function jsonEscape(s: string): string {
	// JSON.stringify produces '"value"' with surrounding quotes. Go's encoder
	// also escapes <, >, & and the JS line separators U+2028/U+2029.
	return JSON.stringify(s)
		.slice(1, -1)
		.replace(
			/[<>&\u2028\u2029]/g,
			(c) => `\\u${c.charCodeAt(0).toString(16).padStart(4, '0')}`,
		)
}

// ── Validate a single file entry ─────────────────────────────────────────────

function validateFileEntry(f: FileEntry): Error | null {
	// id must be unpadded base64url of exactly ID_SIZE bytes.
	const idBytes = b64uDecode(f.id)
	if (idBytes.length !== ID_SIZE) {
		return ErrInvalidPayload
	}
	if (f.name.length === 0) {
		return ErrInvalidPayload
	}
	if (f.size < 0 || !Number.isInteger(f.size)) {
		return ErrInvalidPayload
	}
	return null
}

// ── Marshal ──────────────────────────────────────────────────────────────────

/**
 * Produce byte-identical JSON to Go's `json.Marshal(Payload)`.
 * Field order matches Go's struct: kind, text, files (omitted when empty).
 */
export function marshal(payload: Payload): Uint8Array {
	if (payload.kind !== 'text' && payload.kind !== 'files') {
		throw ErrUnknownKind
	}
	if (payload.kind === 'text') {
		if (payload.files && payload.files.length !== 0) {
			throw ErrInvalidPayload
		}
		const text = payload.text ?? ''
		return new TextEncoder().encode(
			`{"kind":"text","text":"${jsonEscape(text)}"}`,
		)
	}
	// kind === 'files'
	if (!payload.files || payload.files.length < 1 || payload.files.length > 50) {
		throw ErrInvalidPayload
	}
	for (const f of payload.files) {
		const err = validateFileEntry(f)
		if (err !== null) throw err
	}
	const entries = payload.files.map((f) => {
		return (
			`{"id":"${jsonEscape(f.id)}"` +
			`,` +
			`"name":"${jsonEscape(f.name)}"` +
			`,` +
			`"type":"${jsonEscape(f.type)}"` +
			`,` +
			`"size":${f.size}` +
			`}`
		)
	})
	// Same field order as Go MarshalPayload: a files payload keeps the
	// optional text message next to the attachments.
	return new TextEncoder().encode(
		`{"kind":"files","text":"${jsonEscape(payload.text ?? '')}","files":[${entries.join(',')}]}`,
	)
}

// ── Unmarshal ────────────────────────────────────────────────────────────────

/**
 * Strictly parse and validate a payload from JSON bytes (spec §3.4).
 *
 * Rejects:
 * - Unknown keys (exact case match required, not just case-insensitive)
 * - Trailing non-whitespace data (JSON.parse handles this; extra keys checked)
 * - Wrong kind or kind/rule mismatches (text+files, files with no files)
 * - Invalid file entries (bad id, empty name, negative size)
 */
export function unmarshal(data: Uint8Array): Payload {
	const input = new TextDecoder().decode(data)
	let obj: Record<string, unknown>
	try {
		obj = JSON.parse(input) as Record<string, unknown>
	} catch {
		throw new Error('suite1: unmarshal payload')
	}
	if (typeof obj !== 'object' || obj === null || Array.isArray(obj)) {
		throw ErrInvalidPayload
	}

	// Reject unknown top-level keys (exact case).
	const topKeys = Object.keys(obj)
	for (const key of topKeys) {
		if (!KNOWN_PAYLOAD_KEYS[key]) {
			throw ErrInvalidPayload
		}
	}

	// Must have "kind".
	const kind = obj.kind
	if (kind !== 'text' && kind !== 'files') {
		throw ErrUnknownKind
	}

	if (kind === 'text') {
		if (
			obj.files &&
			Array.isArray(obj.files) &&
			(obj.files as unknown[]).length > 0
		) {
			throw ErrInvalidPayload
		}
		return {
			kind: 'text',
			text: typeof obj.text === 'string' ? obj.text : '',
		}
	}

	// kind === 'files'
	const filesVal = obj.files
	if (
		!filesVal ||
		!Array.isArray(filesVal) ||
		filesVal.length < 1 ||
		filesVal.length > 50
	) {
		throw ErrInvalidPayload
	}
	if (topKeys.length === 2 && !topKeys.includes('files')) {
		throw ErrInvalidPayload
	}

	const files: FileEntry[] = []
	for (const entry of filesVal as unknown[]) {
		if (typeof entry !== 'object' || entry === null || Array.isArray(entry)) {
			throw ErrInvalidPayload
		}
		// Check exact file entry keys.
		const fKeys = Object.keys(entry as Record<string, unknown>)
		for (const k of fKeys) {
			if (!KNOWN_FILE_KEYS[k]) {
				throw ErrInvalidPayload
			}
		}
		const id = (entry as Record<string, unknown>).id
		const name = (entry as Record<string, unknown>).name
		const ftype = (entry as Record<string, unknown>).type
		const size = (entry as Record<string, unknown>).size

		// Validate id: b64u-encoded 16 bytes.
		if (typeof id !== 'string') throw ErrInvalidPayload
		let idBytes: Uint8Array
		try {
			idBytes = b64uDecode(id)
		} catch {
			throw ErrInvalidPayload
		}
		if (idBytes.length !== ID_SIZE) throw ErrInvalidPayload

		// Validate name: non-empty string.
		if (typeof name !== 'string' || name.length === 0) throw ErrInvalidPayload

		// Validate type: string.
		if (typeof ftype !== 'string') throw ErrInvalidPayload

		// Validate size: non-negative integer.
		if (typeof size !== 'number' || size < 0 || !Number.isInteger(size))
			throw ErrInvalidPayload

		files.push({ id, name, type: ftype, size })
	}
	return {
		kind: 'files',
		text: typeof obj.text === 'string' ? obj.text : '',
		files,
	}
}
