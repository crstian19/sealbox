// Request-a-secret API glue and pure helpers (spec §4, §5). The crypto runs
// in the browser (suite 2): the request pages load it lazily with
// `await import('#lib/crypto/suite2.ts')`, so the HPKE library never lands in
// the bundle of the share pages — this module must not import it.

import { decode, encode, tokenHash } from '#lib/crypto/index.ts'
import { api } from './sealbox'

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

/** readResponse spends the request's single view and returns the envelope. */
export async function readResponse(
	idText: string,
	readToken: Uint8Array,
): Promise<Uint8Array> {
	const r = await api<{ envelope: string }>(
		'POST',
		`/requests/${idText}/read`,
		{
			token: readToken,
		},
	)
	return decode(r.envelope)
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
