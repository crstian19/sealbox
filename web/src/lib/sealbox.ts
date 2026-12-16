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
import { readFileBytes } from './files'
import { t } from './i18n.svelte'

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

/**
 * The backend could not answer (any 5xx, including the uniform 503 that a
 * store or limiter fault produces): a temporary failure the caller
 * must show as retryable, never as a verdict on the secret or the request.
 */
export class Backend extends Error {}

/**
 * No answer arrived: the request never left, or its reply was lost on the way
 * back. It says nothing about the secret. A call that changes something may
 * have run on the server all the same, so the caller must not claim either.
 */
export class Network extends Error {}

/**
 * request is fetch with the options every API call shares. A failure to get
 * an answer becomes Network; an abort the caller asked for stays an abort.
 */
async function request(path: string, init: RequestInit): Promise<Response> {
	try {
		return await fetch(`/api${path}`, {
			...init,
			cache: 'no-store',
			credentials: 'same-origin',
			referrerPolicy: 'no-referrer',
		})
	} catch (err) {
		if (init.signal?.aborted) throw err
		throw new Network()
	}
}

/** check maps an error status to the error the pages tell apart (spec §5). */
function check(res: Response, what: string): void {
	if (res.status === 401) throw new Unauthorized()
	if (res.status === 403) throw new CreateRestricted()
	if (res.status === 404) throw new NotFound()
	if (res.status === 429)
		throw new RateLimited(Number(res.headers.get('Retry-After') ?? '60'))
	if (res.status >= 500) throw new Backend()
	if (!res.ok) throw new Error(`${what} ${res.status}`)
}

/** putBlob uploads one encrypted blob with the token of its flow (§3.1, §4.3). */
export async function putBlob(
	path: string,
	token: Uint8Array,
	blob: Blob,
	signal?: AbortSignal,
): Promise<void> {
	const res = await request(path, {
		method: 'PUT',
		headers: {
			Authorization: `Sealbox ${encode(token)}`,
			'Content-Type': 'application/octet-stream',
		},
		body: blob,
		signal,
	})
	check(res, 'upload')
}

/** The §9 limits the pages read; GET /api/limits carries more, unread here. */
export interface Limits {
	max_text_bytes: number
	max_file_bytes: number
	max_upload_bytes: number
	max_files: number
}

/**
 * DEFAULT_MAX_TEXT_BYTES is the §9 text limit the server ships with. It only
 * shapes the counter before /api/limits answers: the server's max_text_bytes
 * wins as soon as it is known.
 */
export const DEFAULT_MAX_TEXT_BYTES = 65536

/** fetchLimits reads the §9 limits (GET /api/limits). The endpoint creates
 * nothing, so every page that needs a limit can ask before it starts. */
export async function fetchLimits(): Promise<Limits> {
	return api<Limits>('GET', '/limits')
}

/** Low-level API call used by the secret and the request clients (§5). */
export async function api<T>(
	method: string,
	path: string,
	opts: { token?: Uint8Array; body?: unknown; signal?: AbortSignal } = {},
): Promise<T> {
	// The create routes require a JSON media type even when the body is
	// optional and absent: a cross-site form cannot set it, so it cannot
	// reserve a record in a visitor's name (spec §5, §9).
	const headers: Record<string, string> = { 'Content-Type': 'application/json' }
	if (opts.token) headers.Authorization = `Sealbox ${encode(opts.token)}`
	const res = await request(path, {
		method,
		headers,
		body: opts.body === undefined ? undefined : JSON.stringify(opts.body),
		signal: opts.signal,
	})
	check(res, `api ${method}`)
	if (res.status === 204) return undefined as T
	try {
		return (await res.json()) as T
	} catch (err) {
		if (opts.signal?.aborted) throw err
		// The status arrived and the body was cut: the same lost answer.
		throw new Network()
	}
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
}

/**
 * createSecret reserves, encrypts and stores a secret (spec §3.1).
 *
 * opts.files attaches files (spec §3.6): each file is encrypted as a STREAM
 * blob and PUT with the creator token before the complete call. The file
 * name and type live only in the encrypted manifest, never in a URL or
 * header.
 *
 * opts.signal cancels at any point, the final call included.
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
	// One file at a time: uploadFile reads its plaintext, encrypts it and
	// releases both before the next file starts, so the peak is one plaintext
	// plus one encrypted blob, not the whole set twice over.
	let done = 0
	for (const f of files) {
		opts.signal?.throwIfAborted()
		await uploadFile(id, srv, creatorToken, keys.root, f, opts.signal)
		done++
		opts.onProgress?.(done, files.length)
	}

	const complete = {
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
	}
	try {
		await api('PUT', `/secrets/${reserved.id}`, {
			token: creatorToken,
			body: complete,
			signal: opts.signal,
		})
		// A cancel that raced the answer still counts.
		opts.signal?.throwIfAborted()
	} catch (err) {
		// The record may already be complete. Nobody has its link, but a
		// cancelled secret should not wait for its expiry on the server.
		if (opts.signal?.aborted) {
			void burn(reserved.id, decode(reserved.manage_token)).catch(() => {})
		}
		throw err
	}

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
	}
}

/** One file to attach: the browser File plus the derived STREAM parameters. */
export interface FileInput {
	fileId: string
	name: string
	type: string
	size: number
	paddedSize: number
	/**
	 * The plaintext File. createSecret reads, encrypts and uploads the files
	 * one at a time, so only one plaintext and one encrypted blob are ever
	 * in memory together.
	 */
	file: File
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
	// The server requires an exact Content-Length (§9): a streamed body uses
	// chunked transfer encoding, which it rejects. Buffer the encrypted blob
	// so fetch sends a fixed-length body. One file is in flight at a time, so
	// the peak stays one plaintext plus one encrypted blob even at the §9
	// per-file maximum.
	const data = await readFileBytes(f.file)
	const blob = new Blob([
		(await encryptFile(root, srv, id, decode(f.fileId), data)) as BlobPart,
	])
	await putBlob(
		`/secrets/${encode(id)}/files/${f.fileId}`,
		creatorToken,
		blob,
		signal,
	)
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
	fileExpiresAt: Date | null
	viewsLeft: number
}> {
	const id = decode(idText)
	const keys = await deriveKeys(k, id, enc.encode(password), desc)
	const r = await api<{
		envelope: string
		srv: string
		views_left: number
		file_grants: { token: string; file_id: string; expires_at?: string }[]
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
		fileExpiresAt:
			(r.file_grants ?? [])
				.map((g) => date(g.expires_at))
				.find((d): d is Date => d !== null) ?? null,
		viewsLeft: r.views_left,
	}
}

/**
 * downloadFile opens one blob and decrypts it into the plaintext chunks: the
 * caller consumes them as they verify and picks the sink (spec §3.6).
 */
export async function downloadFile(
	idText: string,
	fileId: string,
	grantToken: Uint8Array,
	root: Uint8Array,
	srv: Uint8Array,
	fileLen: number,
	signal?: AbortSignal,
): Promise<AsyncIterable<Uint8Array>> {
	const res = await fetch(`/api/secrets/${idText}/files/${fileId}`, {
		method: 'GET',
		headers: { Authorization: `Sealbox ${b64uEncode(grantToken)}` },
		cache: 'no-store',
		credentials: 'same-origin',
		referrerPolicy: 'no-referrer',
		signal,
	})
	if (res.status === 404) throw new NotFound()
	if (!res.ok) throw new Error(`download failed: ${res.status}`)
	if (!res.body) throw new Error('download: empty body')
	return decryptFile(
		root,
		srv,
		decode(idText),
		decode(fileId),
		fileLen,
		res.body,
	)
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

/**
 * keyFromInput reads what the reader pasted into the split-link key field: a
 * bare key, a fragment, or a whole link. A whole link is accepted only when
 * its secret id is this page's; another secret's link is reported as such so
 * a key is never tried against the wrong record.
 */
export function keyFromInput(
	raw: string,
	id: string,
): { key: string } | { error: 'invalid' | 'other' } {
	const value = raw.trim()
	const hash = value.indexOf('#')
	if (hash >= 0) {
		const before = value.slice(0, hash)
		let path = before
		try {
			path = new URL(before, 'http://sealbox.invalid').pathname
		} catch {
			// Not a URL: keep the raw path text for the shape check below.
		}
		const match = /\/s\/([A-Za-z0-9_-]{22})\/?$/.exec(path)
		if (match) {
			if (match[1] !== id) return { error: 'other' }
			const after = value.slice(hash + 1)
			return parseKey(after) ? { key: after } : { error: 'invalid' }
		}
	}
	return parseKey(value) ? { key: value } : { error: 'invalid' }
}

export interface Meta {
	desc: KDFDesc
	hasPassword: boolean
	viewsLeft: number
	/** Number of declared files; 0 when no files or the field is missing. */
	filesCount: number
	/**
	 * Sum of the declared padded blob sizes (spec §3.6). The reveal page
	 * uses it to pick a sink before spending a view. 0 when no files or the
	 * field is missing.
	 */
	filesPaddedTotal: number
	/** When the secret itself expires; download grants never outlive it. */
	expiresAt: Date | null
}

/** fetchMeta reads the public metadata with the lookup token; it never burns. */
export async function fetchMeta(idText: string, k: Uint8Array): Promise<Meta> {
	const id = decode(idText)
	const lookup = await lookupToken(k, id)
	const m = await api<{
		kdf: { m_kib: number; t: number; p: number; salt: string } | null
		views_left: number
		expires_at?: string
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
	const files = m.files ?? []
	const filesPaddedTotal = files.reduce(
		(sum, f) => sum + (Number(f.padded_size) || 0),
		0,
	)
	return {
		desc,
		hasPassword: m.kdf !== null,
		viewsLeft: m.views_left,
		filesCount: files.length,
		filesPaddedTotal,
		expiresAt: date(m.expires_at),
	}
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

/**
 * openedLabel returns the label of a secret that was opened: how many views
 * are left, or that the last one deleted it. It is null when the plain state
 * label applies. The manage page and the recent list show the same words.
 */
export function openedLabel(status: Status): string | null {
	if (status.state === 'read' && status.viewsLeft === 0)
		return t('stateReadGone')
	if (
		status.state === 'ready' &&
		status.firstReadAt !== null &&
		status.viewsLeft > 0
	) {
		return status.viewsLeft === 1
			? t('stateOpenedView')
			: t('stateOpenedViews', { n: status.viewsLeft })
	}
	return null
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

/** BURN_TIMEOUT_MS caps the delete call: the confirm sheet cannot be
 * dismissed while its promise is pending, so a silent backend must not leave
 * it stuck open. */
const BURN_TIMEOUT_MS = 15_000

export async function burn(
	idText: string,
	manageToken: Uint8Array,
): Promise<void> {
	await api('DELETE', `/secrets/${idText}`, {
		token: manageToken,
		signal: AbortSignal.timeout(BURN_TIMEOUT_MS),
	})
}

/** takeFragment reads the URL fragment once and removes it from the address bar (spec §3.2). */
export function takeFragment(): string {
	const f = location.hash.slice(1)
	if (f)
		history.replaceState(history.state, '', location.pathname + location.search)
	return f
}

/**
 * reloadOnFragmentChange restarts the page when the fragment changes in
 * place: opening another link in the same tab does not reload it, and the
 * secret or the key lives in that fragment (spec §3.2). Returns the cleanup
 * onMount needs, so the listener does not outlive the page.
 */
export function reloadOnFragmentChange(): () => void {
	const restart = () => location.reload()
	window.addEventListener('hashchange', restart)
	return () => window.removeEventListener('hashchange', restart)
}
