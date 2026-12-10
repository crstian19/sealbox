// The browser side of the link flow (spec §3): the API calls and the crypto
// that wraps them. Keys never leave this module except inside the URL
// fragment the caller builds.

import {
	encode as b64uEncode,
	decode,
	decryptFile,
	defaultKDF,
	deriveKeys,
	encode,
	encryptFile,
	type FileEntry,
	type KDFDesc,
	lookupToken,
	marshal,
	open,
	type Payload,
	seal,
	tokenHash,
	unmarshal,
} from './crypto'

const enc = new TextEncoder()

/** Any failure the reader must not be able to tell apart (spec §5). */
export class NotFound extends Error {}

/** The server requires a login (session expired or missing) to create. */
export class Unauthorized extends Error {}

/** Creation is restricted to a set of networks on this instance (spec §5). */
export class CreateRestricted extends Error {}

/** A request limit was hit (spec §9). */
export class RateLimited extends Error {
	constructor(public retryAfter: number) {
		super('rate limited')
	}
}

export interface Limits {
	max_text_bytes: number
	default_views: number
	max_views: number
	default_expiry_seconds: number
	max_expiry_seconds: number
	max_file_bytes: number
	max_upload_bytes: number
	max_files: number
}

/** Low-level API call used by the secret and the request clients (§5). */
export async function api<T>(
	method: string,
	path: string,
	opts: { token?: Uint8Array; body?: unknown } = {},
): Promise<T> {
	const headers: Record<string, string> = {}
	if (opts.token) headers.Authorization = `Sealbox ${encode(opts.token)}`
	if (opts.body !== undefined) headers['Content-Type'] = 'application/json'
	const res = await fetch(`/api${path}`, {
		method,
		headers,
		body: opts.body === undefined ? undefined : JSON.stringify(opts.body),
		cache: 'no-store',
		credentials: 'same-origin',
		referrerPolicy: 'no-referrer',
	})
	if (res.status === 401) throw new Unauthorized()
	if (res.status === 403) throw new CreateRestricted()
	if (res.status === 404) throw new NotFound()
	if (res.status === 429)
		throw new RateLimited(Number(res.headers.get('Retry-After') ?? '60'))
	if (!res.ok) throw new Error(`api ${method} ${res.status}`)
	if (res.status === 204) return undefined as T
	return (await res.json()) as T
}

export interface Created {
	id: string
	manageToken: Uint8Array
	link: string
	linkNoKey: string
	key: string
	manageLink: string
	views: number
	expiresAt: Date
	files?: FileAttachment[]
}

/** One file attached to a secret, with everything needed to upload it. */
export interface FileAttachment {
	fileId: string
	name: string
	type: string
	size: number
	paddedSize: number
}

/**
 * createSecret reserves, encrypts and stores a secret (spec §3.1).
 *
 * opts.files attaches files (spec §3.6): each file is encrypted as a STREAM
 * blob and PUT with the creator token before the complete call. The file
 * name and type live only in the encrypted manifest, never in a URL or
 * header.
 */
export async function createSecret(
	text: string,
	views: number,
	expirySeconds: number,
	password: string,
	opts: {
		files?: FileInput[]
		onProgress?: (done: number, total: number) => void
		signal?: AbortSignal
	} = {},
): Promise<Created> {
	const files = opts.files ?? []
	const reserved = await api<{
		id: string
		creator_token: string
		manage_token: string
		srv: string
	}>('POST', '/secrets', {
		body: {
			views,
			expiry_seconds: expirySeconds,
			files: files.map((f) => ({
				file_id: f.fileId,
				padded_size: f.paddedSize,
			})),
		},
	})
	const id = decode(reserved.id)
	const creatorToken = decode(reserved.creator_token)
	const srv = decode(reserved.srv)
	const k = crypto.getRandomValues(new Uint8Array(32))
	const desc: KDFDesc = password
		? defaultKDF(crypto.getRandomValues(new Uint8Array(16)))
		: {}
	const keys = await deriveKeys(k, id, enc.encode(password), desc)

	// The manifest carries file name and type inside the encrypted payload
	// (spec §3.4), never in a URL, header or the reserve body.
	const manifest: FileEntry[] = files.map((f) => ({
		id: f.fileId,
		name: f.name,
		type: f.type,
		size: f.size,
	}))
	const payload: Payload =
		files.length > 0
			? { kind: 'files', text, files: manifest }
			: { kind: 'text', text }
	const envelope = await seal(keys.encKey, id, desc, marshal(payload))

	// Upload every file blob first (spec §3.1 step 4), then complete (step 5).
	// The record becomes ready only when the envelope and every blob are in.
	let done = 0
	for (const f of files) {
		opts.signal?.throwIfAborted()
		await uploadFile(id, srv, creatorToken, keys.root, f, opts.signal)
		done++
		opts.onProgress?.(done, files.length)
	}

	await api('PUT', `/secrets/${reserved.id}`, {
		token: creatorToken,
		body: {
			lookup_hash: encode(await tokenHash(keys.lookupToken)),
			read_hash: encode(await tokenHash(keys.readToken)),
			kdf: password
				? {
						m_kib: desc.MemoryKiB,
						t: desc.Time,
						p: desc.Threads,
						salt: encode(desc.Salt as Uint8Array),
					}
				: undefined,
			envelope: encode(envelope),
		},
	})

	const base = `${location.origin}/s/${reserved.id}`
	const key = encode(k)
	return {
		id: reserved.id,
		manageToken: decode(reserved.manage_token),
		link: `${base}#1.${key}`,
		linkNoKey: base,
		key,
		manageLink: `${base}/manage#1.${reserved.manage_token}`,
		views,
		expiresAt: new Date(Date.now() + expirySeconds * 1000),
		files: files.map((f) => ({
			fileId: f.fileId,
			name: f.name,
			type: f.type,
			size: f.size,
			paddedSize: f.paddedSize,
		})),
	}
}

/** One file to attach: the browser File plus the derived STREAM parameters. */
export interface FileInput {
	fileId: string
	name: string
	type: string
	size: number
	paddedSize: number
	/** The plaintext bytes, read from the File. */
	data: Uint8Array
}

/**
 * uploadFile streams one encrypted blob with the creator token (§3.1 step 4).
 *
 * The file key is derived from root || srv (§3.3): srv comes from the reserve
 * response, so the browser never needs to trust the server with the key.
 * encryptFile draws the file nonce itself and writes it as the blob header;
 * the exact Content-Length is the declared padded size, which the server
 * checks (§9).
 */
async function uploadFile(
	id: Uint8Array,
	srv: Uint8Array,
	creatorToken: Uint8Array,
	root: Uint8Array,
	f: FileInput,
	signal?: AbortSignal,
): Promise<void> {
	const stream = await encryptFile(
		root,
		srv,
		id,
		decode(f.fileId),
		f.size,
		f.data,
	)
	// The server requires an exact Content-Length (§9): a streamed body uses
	// chunked transfer encoding, which it rejects. Buffer the encrypted blob
	// so fetch sends a fixed-length body. Files are at most max_file_bytes
	// (100 MiB default), well within the in-memory budget.
	const chunks: Uint8Array[] = []
	const reader = stream.getReader()
	for (;;) {
		const { done, value } = await reader.read()
		if (done) break
		chunks.push(value)
	}
	const blob = new Blob(chunks as BlobPart[])
	const res = await fetch(`/api/secrets/${encode(id)}/files/${f.fileId}`, {
		method: 'PUT',
		headers: {
			Authorization: `Sealbox ${b64uEncode(creatorToken)}`,
			'Content-Type': 'application/octet-stream',
		},
		body: blob,
		cache: 'no-store',
		credentials: 'same-origin',
		referrerPolicy: 'no-referrer',
		signal,
	})
	if (!res.ok) throw new Error(`upload failed: ${res.status}`)
}

/** readSecretFiles spends one view and returns the manifest and download grants. */
export async function readSecretFiles(
	idText: string,
	k: Uint8Array,
	desc: KDFDesc,
	password: string,
): Promise<{
	text: string
	files: FileEntry[]
	srv: Uint8Array
	root: Uint8Array
	fileGrants: { fileId: string; token: Uint8Array }[]
	viewsLeft: number
}> {
	const id = decode(idText)
	const keys = await deriveKeys(k, id, enc.encode(password), desc)
	const r = await api<{
		envelope: string
		srv: string
		views_left: number
		file_grants: { token: string; file_id: string }[]
	}>('POST', `/secrets/${idText}/read`, { token: keys.readToken })
	const payload = unmarshal(
		await open(keys.encKey, id, desc, decode(r.envelope)),
	)
	return {
		text: payload.text ?? '',
		files: payload.files ?? [],
		srv: decode(r.srv),
		root: keys.root,
		// Go marshals a nil slice as null; default to an empty list.
		fileGrants: (r.file_grants ?? []).map((g) => ({
			fileId: g.file_id,
			token: decode(g.token),
		})),
		viewsLeft: r.views_left,
	}
}

/** downloadFile streams one blob through decryptFile and returns the plaintext. */
export async function downloadFile(
	idText: string,
	fileId: string,
	grantToken: Uint8Array,
	root: Uint8Array,
	srv: Uint8Array,
	fileLen: number,
	signal?: AbortSignal,
): Promise<ReadableStream<Uint8Array>> {
	const res = await fetch(`/api/secrets/${idText}/files/${fileId}`, {
		method: 'GET',
		headers: { Authorization: `Sealbox ${b64uEncode(grantToken)}` },
		cache: 'no-store',
		credentials: 'same-origin',
		referrerPolicy: 'no-referrer',
		signal,
	})
	if (!res.ok) throw new Error(`download failed: ${res.status}`)
	if (!res.body) throw new Error('download: empty body')
	const chunks = await decryptFile(
		root,
		srv,
		decode(idText),
		decode(fileId),
		fileLen,
		res.body,
	)
	// Re-emit the decrypted plaintext as a stream the caller can consume.
	return new ReadableStream<Uint8Array>({
		async start(controller) {
			try {
				for await (const chunk of chunks) {
					controller.enqueue(chunk)
				}
				controller.close()
			} catch (e) {
				controller.error(e)
			}
		},
	})
}

/** parseKey accepts a fragment ("1.<key>") or a bare 43-character key. */
export function parseKey(raw: string): Uint8Array | null {
	const s = raw.trim().replace(/^#/, '').replace(/^1\./, '')
	if (!/^[A-Za-z0-9_-]{43}$/.test(s)) return null
	try {
		const k = decode(s)
		return k.length === 32 ? k : null
	} catch {
		return null
	}
}

export interface Meta {
	desc: KDFDesc
	hasPassword: boolean
	viewsLeft: number
	expiresAt: Date
	/**
	 * Sum of the declared padded blob sizes (spec §3.6). The reveal page
	 * uses it to pick a sink before spending a view. 0 when no files or the
	 * field is missing.
	 */
	filesPaddedTotal: number
}

/** fetchMeta reads the public metadata with the lookup token; it never burns. */
export async function fetchMeta(idText: string, k: Uint8Array): Promise<Meta> {
	const id = decode(idText)
	const lookup = await lookupToken(k, id)
	const m = await api<{
		kdf: { m_kib: number; t: number; p: number; salt: string } | null
		expires_at: string
		views_left: number
		files?: { padded_size: number }[]
	}>('GET', `/secrets/${idText}/meta`, { token: lookup })
	const desc: KDFDesc = m.kdf
		? {
				MemoryKiB: m.kdf.m_kib,
				Time: m.kdf.t,
				Threads: m.kdf.p,
				Salt: decode(m.kdf.salt),
			}
		: {}
	const filesPaddedTotal = (m.files ?? []).reduce(
		(sum, f) => sum + (Number(f.padded_size) || 0),
		0,
	)
	return {
		desc,
		hasPassword: m.kdf !== null,
		viewsLeft: m.views_left,
		expiresAt: new Date(m.expires_at),
		filesPaddedTotal,
	}
}

/** readSecret spends one view and decrypts the text (spec §6.1). */
export async function readSecret(
	idText: string,
	k: Uint8Array,
	desc: KDFDesc,
	password: string,
): Promise<{ text: string; viewsLeft: number }> {
	const id = decode(idText)
	const keys = await deriveKeys(k, id, enc.encode(password), desc)
	const r = await api<{ envelope: string; views_left: number }>(
		'POST',
		`/secrets/${idText}/read`,
		{ token: keys.readToken },
	)
	const payload = unmarshal(
		await open(keys.encKey, id, desc, decode(r.envelope)),
	)
	return { text: payload.text ?? '', viewsLeft: r.views_left }
}

export interface Status {
	state: 'pending' | 'ready' | 'read' | 'burned' | 'expired'
	viewsLeft: number
	viewsTotal: number
	createdAt: Date | null
	expiresAt: Date | null
	firstReadAt: Date | null
	burnedAt: Date | null
}

function date(s: string | undefined): Date | null {
	if (!s) return null
	const d = new Date(s)
	return Number.isNaN(d.getTime()) || d.getFullYear() < 2000 ? null : d
}

export async function fetchStatus(
	idText: string,
	manageToken: Uint8Array,
): Promise<Status> {
	const s = await api<Record<string, string | number>>(
		'GET',
		`/secrets/${idText}/status`,
		{ token: manageToken },
	)
	return {
		state: s.state as Status['state'],
		viewsLeft: Number(s.views_left),
		viewsTotal: Number(s.views_total),
		createdAt: date(s.created_at as string),
		expiresAt: date(s.expires_at as string),
		firstReadAt: date(s.first_read_at as string),
		burnedAt: date(s.burned_at as string),
	}
}

export async function burn(
	idText: string,
	manageToken: Uint8Array,
): Promise<void> {
	await api('DELETE', `/secrets/${idText}`, { token: manageToken })
}

/** takeFragment reads the URL fragment once and removes it from the address bar (spec §3.2). */
export function takeFragment(): string {
	const f = location.hash.slice(1)
	if (f)
		history.replaceState(history.state, '', location.pathname + location.search)
	return f
}
