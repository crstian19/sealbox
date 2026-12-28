import { afterEach, beforeEach, describe, expect, it, vi } from 'vite-plus/test'
import { getMe, me } from './auth.svelte.js'

function mockFetch(status: number, body: unknown): void {
	vi.stubGlobal(
		'fetch',
		vi.fn(async () => {
			return {
				status,
				ok: status >= 200 && status < 300,
				json: async () => body,
			} as Response
		}),
	)
}

describe('me()', () => {
	beforeEach(() => {
		vi.stubGlobal('location', { origin: 'http://localhost', href: '' })
	})

	afterEach(() => {
		vi.unstubAllGlobals()
	})

	it('404 (auth off) sets state to null', async () => {
		mockFetch(404, null)
		await me()
		expect(getMe()).toBeNull()
	})

	it('network error sets state to null', async () => {
		vi.stubGlobal(
			'fetch',
			vi.fn(async () => {
				throw new Error('network error')
			}),
		)
		await me()
		expect(getMe()).toBeNull()
	})

	it('signed in stores authMode, authenticated and email', async () => {
		mockFetch(200, {
			authMode: 'oidc',
			authenticated: true,
			email: 'user@example.com',
		})
		await me()
		expect(getMe()).toEqual({
			authMode: 'oidc',
			authenticated: true,
			email: 'user@example.com',
		})
	})

	it('signed out stores authMode with authenticated false', async () => {
		mockFetch(200, { authMode: 'github', authenticated: false, email: '' })
		await me()
		expect(getMe()).toEqual({
			authMode: 'github',
			authenticated: false,
			email: '',
		})
	})

	it('bad JSON body sets state to null', async () => {
		mockFetch(200, 'not json')
		await me()
		expect(getMe()).toBeNull()
	})

	it('missing fields in a valid body are normalised', async () => {
		mockFetch(200, { authMode: 'oidc', authenticated: true })
		await me()
		expect(getMe()).toEqual({
			authMode: 'oidc',
			authenticated: true,
			email: '',
		})
	})
})
