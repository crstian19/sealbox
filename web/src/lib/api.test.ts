/**
 * Vitest tests for the error mapping of the API call (spec §5, §9): the
 * create gate answers 403 when creation is restricted to a network, and the
 * pages turn that into a clear message instead of the generic failure.
 */

import { afterEach, describe, expect, it, vi } from 'vitest'

import {
	api,
	CreateRestricted,
	NotFound,
	RateLimited,
	Unauthorized,
} from './sealbox'

/** Stubs fetch with one response and returns the spy. */
function stubFetch(status: number, headers: Record<string, string> = {}) {
	const res = new Response(null, { status, headers })
	const fetchMock = vi.fn().mockResolvedValue(res)
	vi.stubGlobal('fetch', fetchMock)
	return fetchMock
}

afterEach(() => {
	vi.unstubAllGlobals()
})

describe('api error mapping', () => {
	it('maps 403 to CreateRestricted', async () => {
		stubFetch(403)
		await expect(api('POST', '/secrets', {})).rejects.toBeInstanceOf(
			CreateRestricted,
		)
	})

	it('maps 401, 404 and 429 as before', async () => {
		stubFetch(401)
		await expect(api('POST', '/secrets', {})).rejects.toBeInstanceOf(
			Unauthorized,
		)

		stubFetch(404)
		await expect(api('GET', '/secrets/x/meta')).rejects.toBeInstanceOf(NotFound)

		stubFetch(429, { 'Retry-After': '7' })
		await expect(api('POST', '/secrets', {})).rejects.toMatchObject({
			retryAfter: 7,
		})
		await expect(
			api('POST', '/secrets', {}).catch((e) => {
				throw e
			}),
		).rejects.toBeInstanceOf(RateLimited)
	})

	it('still returns the body of a successful call', async () => {
		const fetchMock = vi
			.fn()
			.mockResolvedValue(
				new Response(JSON.stringify({ max_files: 3 }), { status: 200 }),
			)
		vi.stubGlobal('fetch', fetchMock)
		await expect(api('GET', '/limits')).resolves.toEqual({ max_files: 3 })
	})
})
