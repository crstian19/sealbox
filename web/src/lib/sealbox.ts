// The browser side of the link flow (spec §3): the API calls and the crypto
// that wraps them. Keys never leave this module except inside the URL
// fragment the caller builds.

import {
	decode,
	defaultKDF,
	deriveKeys,
	encode,
	type KDFDesc,
	lookupToken,
	marshal,
	open,
	seal,
	tokenHash,
	unmarshal,
} from './crypto'

const enc = new TextEncoder()

/** Any failure the reader must not be able to tell apart (spec §5). */
export class NotFound extends Error {}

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
}

async function api<T>(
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
	if (res.status === 404) throw new NotFound()
	if (res.status === 429)
		throw new RateLimited(Number(res.headers.get('Retry-After') ?? '60'))
	if (!res.ok) throw new Error(`api ${method} ${res.status}`)
	if (res.status === 204) return undefined as T
	return (await res.json()) as T
}

export interface Created {
	link: string
	linkNoKey: string
	key: string
	manageLink: string
	views: number
	expiresAt: Date
}

/** createSecret reserves, encrypts and stores a text secret (spec §3.1). */
export async function createSecret(
	text: string,
	views: number,
	expirySeconds: number,
	password: string,
): Promise<Created> {
	const reserved = await api<{
		id: string
		creator_token: string
		manage_token: string
	}>('POST', '/secrets', {
		body: { views, expiry_seconds: expirySeconds },
	})
	const id = decode(reserved.id)
	const k = crypto.getRandomValues(new Uint8Array(32))
	const desc: KDFDesc = password
		? defaultKDF(crypto.getRandomValues(new Uint8Array(16)))
		: {}
	const keys = await deriveKeys(k, id, enc.encode(password), desc)
	const envelope = await seal(
		keys.encKey,
		id,
		desc,
		marshal({ kind: 'text', text }),
	)

	await api('PUT', `/secrets/${reserved.id}`, {
		token: decode(reserved.creator_token),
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
		link: `${base}#1.${key}`,
		linkNoKey: base,
		key,
		manageLink: `${base}/manage#1.${reserved.manage_token}`,
		views,
		expiresAt: new Date(Date.now() + expirySeconds * 1000),
	}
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
}

/** fetchMeta reads the public metadata with the lookup token; it never burns. */
export async function fetchMeta(idText: string, k: Uint8Array): Promise<Meta> {
	const id = decode(idText)
	const lookup = await lookupToken(k, id)
	const m = await api<{
		kdf: { m_kib: number; t: number; p: number; salt: string } | null
		expires_at: string
		views_left: number
	}>('GET', `/secrets/${idText}/meta`, { token: lookup })
	const desc: KDFDesc = m.kdf
		? {
				MemoryKiB: m.kdf.m_kib,
				Time: m.kdf.t,
				Threads: m.kdf.p,
				Salt: decode(m.kdf.salt),
			}
		: {}
	return {
		desc,
		hasPassword: m.kdf !== null,
		viewsLeft: m.views_left,
		expiresAt: new Date(m.expires_at),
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
