// Request-a-secret API glue and pure helpers (spec §4, §5). The crypto runs
// in the browser (suite 2): the request pages load it lazily with
// `await import('#lib/crypto/suite2.ts')`, so the HPKE library never lands in
// the bundle of the share pages — this module must not import it.

import { decode, encode, tokenHash } from '#lib/crypto/index.ts'
import { api, type Limits, NotFound } from './sealbox'

/** The plain-text byte limit of a response payload (§9), as the create page
 * enforces for secrets: 64 KiB by default. */
export const MAX_TEXT_BYTES = 65536

/** Errors the reader must not be able to tell apart (§5), re-exported for the
 * request pages. */
export { NotFound, RateLimited, Unauthorized } from './sealbox'

/** Request limits the reserve response carries (§4.3, §9). */
export interface RequestLimits {
	/** Request lifetime when the caller asks for none (7 days). */
	defaultTtlSeconds: number
	/** Upper bound of a TTL the client may ask for. */
	maxTtlSeconds: number
	/** Largest legal decoded response envelope. */
	maxResponseBytes: number
	/** Largest response text the responded envelope can hold. */
	maxTextBytes: number
}

/** One pending request reservation, enough to complete it (§4.1). */
export interface RequestReservation {
	/** Request id as base64url (22 chars). */
	idText: string
	/** Creator token: authorises the completion while the record is pending. */
	creatorToken: Uint8Array
	limits: RequestLimits
}

/** reserveRequest reserves a request record (POST /api/requests). */
export async function reserveRequest(): Promise<RequestReservation> {
	const r = await api<{
		id: string
		creator_token: string
		limits: {
			default_ttl_seconds: number
			max_ttl_seconds: number
			max_response_bytes: number
			max_text_bytes: number
		}
	}>('POST', '/requests')
	return {
		idText: r.id,
		creatorToken: decode(r.creator_token),
		limits: {
			defaultTtlSeconds: r.limits.default_ttl_seconds,
			maxTtlSeconds: r.limits.max_ttl_seconds,
			maxResponseBytes: r.limits.max_response_bytes,
			maxTextBytes: r.limits.max_text_bytes,
		},
	}
}

/**
 * completeRequest finishes a pending request (PUT /api/requests/{id}, §4.2)
 * with the base64url X-Wing public key, both token hashes and the TTL.
 */
export async function completeRequest(
	idText: string,
	creatorToken: Uint8Array,
	opts: {
		pk: Uint8Array
		readToken: Uint8Array
		respondToken: Uint8Array
		ttlSeconds?: number
	},
): Promise<void> {
	await api('PUT', `/requests/${idText}`, {
		token: creatorToken,
		body: {
			pk: encode(opts.pk),
			read_hash: encode(await tokenHash(opts.readToken)),
			respond_hash: encode(await tokenHash(opts.respondToken)),
			// Undefined falls back to the server's default TTL (§4.3).
			ttl_seconds: opts.ttlSeconds,
		},
	})
}

/**
 * fetchLimits reads the §9 limits (GET /api/limits), the same server
 * variables the secret pages use. The respond page needs the file limits
 * before it can attach anything; the endpoint creates nothing.
 */
export async function fetchLimits(): Promise<Limits> {
	return api<Limits>('GET', '/limits')
}

/**
 * fetchRequestKey reads the X-Wing public key the requester published
 * (GET /api/requests/{id}, respond token, §4.2). The caller must check the
 * H(pk) carried by its link with `checkKey` before encrypting.
 */
export async function fetchRequestKey(
	idText: string,
	respondToken: Uint8Array,
): Promise<Uint8Array> {
	const r = await api<{ pk: string }>('GET', `/requests/${idText}`, {
		token: respondToken,
	})
	return decode(r.pk)
}

/** sendResponse uploads the first response (first write wins, §4.3). */
export async function sendResponse(
	idText: string,
	respondToken: Uint8Array,
	envelope: Uint8Array,
): Promise<void> {
	await api('PUT', `/requests/${idText}/response`, {
		token: respondToken,
		body: { envelope: encode(envelope) },
	})
}

/** One file of a response declaration (§4.3): id and padded blob size. */
export interface DeclaredFile {
	fileId: string
	paddedSize: number
}

/** One response upload reservation: the upload token of the sender (§4.3). */
export interface ResponseReservation {
	uploadToken: Uint8Array
	expiresAt: Date
}

/**
 * declareResponseFiles claims the response for this sender when it carries
 * files (POST /api/requests/{id}/response, respond token, §4.3). It is the
 * first write: another sender gets the uniform NotFound until the window
 * lapses.
 */
export async function declareResponseFiles(
	idText: string,
	respondToken: Uint8Array,
	files: DeclaredFile[],
): Promise<ResponseReservation> {
	const r = await api<{ upload_token: string; expires_at: string }>(
		'POST',
		`/requests/${idText}/response`,
		{
			token: respondToken,
			body: {
				files: files.map((f) => ({
					file_id: f.fileId,
					padded_size: f.paddedSize,
				})),
			},
		},
	)
	return {
		uploadToken: decode(r.upload_token),
		expiresAt: new Date(r.expires_at),
	}
}

/**
 * uploadResponseFile streams one encrypted blob with the response upload
 * token (PUT /api/requests/{id}/response/files/{file_id}, §4.3). The server
 * requires an exact Content-Length: the caller buffers the encrypted blob
 * into a Blob, as the secret create page does.
 */
export async function uploadResponseFile(
	idText: string,
	fileId: string,
	uploadToken: Uint8Array,
	blob: Blob,
	signal?: AbortSignal,
): Promise<void> {
	const res = await fetch(`/api/requests/${idText}/response/files/${fileId}`, {
		method: 'PUT',
		headers: {
			Authorization: `Sealbox ${encode(uploadToken)}`,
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

/**
 * completeResponse stores the response envelope and finishes the file
 * response (PUT /api/requests/{id}/response/complete, upload token, §4.3).
 */
export async function completeResponse(
	idText: string,
	uploadToken: Uint8Array,
	envelope: Uint8Array,
): Promise<void> {
	await api('PUT', `/requests/${idText}/response/complete`, {
		token: uploadToken,
		body: { envelope: encode(envelope) },
	})
}

/** Public metadata of a completed response (§3.6, §4.3). */
export interface ResponseMeta {
	/** Sum of the declared padded blob sizes; 0 for a text-only response. */
	filesPaddedTotal: number
	expiresAt: Date
}

/**
 * fetchResponseMeta reads the declared padded sizes with the read token
 * (GET /api/requests/{id}/response/meta, §4.3). It never burns the response,
 * so the open page can refuse a download before spending its single view.
 */
export async function fetchResponseMeta(
	idText: string,
	readToken: Uint8Array,
): Promise<ResponseMeta> {
	const r = await api<{
		expires_at: string
		files?: { padded_size: number }[]
	}>('GET', `/requests/${idText}/response/meta`, { token: readToken })
	const filesPaddedTotal = (r.files ?? []).reduce(
		(sum, f) => sum + (Number(f.padded_size) || 0),
		0,
	)
	return {
		filesPaddedTotal,
		expiresAt: new Date(r.expires_at),
	}
}

/** One download grant of a response file (§4.3). */
export interface ResponseFileGrant {
	fileId: string
	token: Uint8Array
}

/** What a read returns: the envelope and one grant per declared file. */
export interface ResponseRead {
	envelope: Uint8Array
	fileGrants: ResponseFileGrant[]
}

/**
 * readResponse spends the request's single view and returns the envelope and
 * the download grants of its files (§4.3). A text-only response has no
 * grants.
 */
export async function readResponse(
	idText: string,
	readToken: Uint8Array,
): Promise<ResponseRead> {
	const r = await api<{
		envelope: string
		file_grants?: { token: string; file_id: string }[]
	}>('POST', `/requests/${idText}/read`, { token: readToken })
	return {
		envelope: decode(r.envelope),
		fileGrants: (r.file_grants ?? []).map((g) => ({
			fileId: g.file_id,
			token: decode(g.token),
		})),
	}
}

/**
 * fetchResponseBlob opens the encrypted bytes of one response file with its
 * download grant (GET /api/requests/{id}/response/files/{file_id}, §4.3).
 * The caller decrypts the stream with suite 2; this module never imports the
 * HPKE library.
 */
export async function fetchResponseBlob(
	idText: string,
	fileId: string,
	grantToken: Uint8Array,
	signal?: AbortSignal,
): Promise<ReadableStream<Uint8Array>> {
	const res = await fetch(`/api/requests/${idText}/response/files/${fileId}`, {
		method: 'GET',
		headers: { Authorization: `Sealbox ${encode(grantToken)}` },
		cache: 'no-store',
		credentials: 'same-origin',
		referrerPolicy: 'no-referrer',
		signal,
	})
	if (res.status === 404) throw new NotFound()
	if (!res.ok) throw new Error(`download failed: ${res.status}`)
	if (!res.body) throw new Error('download: empty body')
	return res.body
}

// ── Pure glue ───────────────────────────────────────────────────────────────

/**
 * The TTL steps the request page offers, in seconds. The server caps the
 * list with maxTtlSeconds (§4.3) and adds itself when it falls between two
 * steps, so the cap is always a choice.
 */
const TTL_STEPS = [3600, 24 * 3600, 7 * 86400, 30 * 86400]

export function ttlChoices(maxTtlSeconds: number): number[] {
	const steps = TTL_STEPS.filter((s) => s <= maxTtlSeconds)
	const last = steps[steps.length - 1]
	if (last === undefined || last < maxTtlSeconds) {
		steps.push(maxTtlSeconds)
	}
	return steps
}

/**
 * The two links of one request (§4.2): publicLink goes to whoever has the
 * secret, privateLink stays with the requester. Both carry suite 2
 * fragments that the caller builds in the request pages.
 */
export function requestLinks(
	origin: string,
	idText: string,
	publicFragment: string,
	privateFragment: string,
): { publicLink: string; privateLink: string } {
	const base = `${origin.replace(/\/+$/, '')}/r/${idText}`
	return {
		publicLink: `${base}#${publicFragment}`,
		privateLink: `${base}/open#${privateFragment}`,
	}
}
