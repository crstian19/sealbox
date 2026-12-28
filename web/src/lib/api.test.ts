/**
 * Vitest tests for the error mapping of the API call (spec §5, §9): the
 * create gate answers 403 when creation is restricted to a network, and the
 * pages turn that into a clear message instead of the generic failure.
 */

import { afterEach, describe, expect, it, vi } from 'vite-plus/test'

import { uploadResponseFile } from './requests'
import {
	api,
	Backend,
	burn,
	CreateRestricted,
	keyFromInput,
	Network,
	NotFound,
	putBlob,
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

	it('maps a 429 on a file upload too, so the page can say how long to wait', async () => {
		stubFetch(429, { 'Retry-After': '20' })
		const token = new Uint8Array(32)
		await expect(
			uploadResponseFile('x', 'y', token, new Blob([])),
		).rejects.toMatchObject({ retryAfter: 20 })
	})

	it('gives burn a timeout so the confirm sheet cannot stay pending forever', async () => {
		const fetchMock = stubFetch(204)
		await burn('x', new Uint8Array(32))
		const init = fetchMock.mock.calls[0]?.[1] as RequestInit
		expect(init.method).toBe('DELETE')
		expect(init.signal).toBeInstanceOf(AbortSignal)
	})

	it('maps 5xx to Backend, a retryable fault and never a verdict', async () => {
		// The uniform 503 is a temporary backend fault: the pages
		// must offer a retry, not the terminal gone state.
		stubFetch(503)
		await expect(api('GET', '/secrets/x/meta')).rejects.toBeInstanceOf(Backend)

		stubFetch(500)
		await expect(api('POST', '/secrets/x/read', {})).rejects.toBeInstanceOf(
			Backend,
		)

		stubFetch(502)
		const err = await api('GET', '/limits').catch((e: unknown) => e)
		expect(err).toBeInstanceOf(Backend)
		expect(err).not.toBeInstanceOf(NotFound)
	})

	it('maps a call with no answer to Network, never to a verdict', async () => {
		vi.stubGlobal('fetch', vi.fn().mockRejectedValue(new TypeError('failed')))
		const err = await api('GET', '/secrets/x/meta').catch((e: unknown) => e)
		expect(err).toBeInstanceOf(Network)
		expect(err).not.toBeInstanceOf(Backend)
		expect(err).not.toBeInstanceOf(NotFound)
		await expect(
			putBlob('/x', new Uint8Array(32), new Blob()),
		).rejects.toBeInstanceOf(Network)
	})

	it('maps an answer cut halfway to Network', async () => {
		vi.stubGlobal(
			'fetch',
			vi.fn().mockResolvedValue(new Response('{"envelope":"AA', {})),
		)
		await expect(api('POST', '/secrets/x/read')).rejects.toBeInstanceOf(Network)
	})

	it('leaves an abort the caller asked for as it is', async () => {
		vi.stubGlobal(
			'fetch',
			vi.fn((_: string, init: RequestInit) => {
				init.signal?.throwIfAborted()
				return Promise.resolve(new Response(null, { status: 204 }))
			}),
		)
		const signal = AbortSignal.abort()
		await expect(api('PUT', '/secrets/x', { signal })).rejects.toMatchObject({
			name: 'AbortError',
		})
	})

	it('always declares a JSON body, even when there is none', async () => {
		// POST /api/requests reserves with no body, and the create routes
		// answer 415 without the media type: a cross-site form cannot set it
		// (spec §5, §9).
		const fetchMock = stubFetch(200)
		await api('POST', '/requests').catch(() => undefined)
		const [url, init] = fetchMock.mock.calls[0] as [string, RequestInit]
		expect(url).toBe('/api/requests')
		expect((init.headers as Record<string, string>)['Content-Type']).toBe(
			'application/json',
		)
		expect(init.body).toBeUndefined()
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

describe('keyFromInput', () => {
	const key = 'A'.repeat(43)
	const id = '0123456789abcdef012345'
	const other = 'fedcba9876543210fedcba'

	it.each([
		['a bare key', key, { key }],
		['a fragment', `1.${key}`, { key: `1.${key}` }],
		['a hashed fragment', `#1.${key}`, { key: `#1.${key}` }],
		[
			'a full link of this secret',
			`https://seal.example/s/${id}#1.${key}`,
			{ key: `1.${key}` },
		],
		[
			'a relative link of this secret',
			`/s/${id}#1.${key}`,
			{ key: `1.${key}` },
		],
		[
			'a full link of another secret',
			`https://seal.example/s/${other}#1.${key}`,
			{ error: 'other' },
		],
		[
			'a relative link of another secret',
			`/s/${other}#1.${key}`,
			{ error: 'other' },
		],
		[
			'a broken key after this secret id',
			`/s/${id}#1.short`,
			{ error: 'invalid' },
		],
		['nonsense', 'not a key or a link', { error: 'invalid' }],
	])('%s', (_, raw, want) => {
		expect(keyFromInput(raw, id)).toEqual(want)
	})
})
