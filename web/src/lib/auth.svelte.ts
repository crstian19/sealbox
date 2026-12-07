// Login state for "login to create". The layout fetches me() at startup and
// the pages read the exported state; the /api/v1/me-dependent gates stay off
// when the server answers 404 (auth off) or the request fails.

/** Auth is off until me() proves otherwise: null state = no login UI. */
export interface Me {
	authMode: string
	authenticated: boolean
	email: string
}

let meState = $state<Me | null>(null)

export function getMe(): Me | null {
	return meState
}

/** me reads GET /api/v1/me. 404 (auth off), a network error or a bad body
 * all mean auth off: meState stays null and every page behaves as today. */
export async function me(): Promise<void> {
	try {
		const res = await fetch('/api/v1/me', {
			cache: 'no-store',
			credentials: 'same-origin',
		})
		if (res.status === 404 || !res.ok) {
			meState = null
			return
		}
		const data = (await res.json()) as Partial<Me> | null
		if (
			!data ||
			typeof data.authMode !== 'string' ||
			typeof data.authenticated !== 'boolean'
		) {
			meState = null
			return
		}
		meState = {
			authMode: data.authMode,
			authenticated: data.authenticated,
			email: typeof data.email === 'string' ? data.email : '',
		}
	} catch {
		// Network error: treat as auth off.
		meState = null
	}
}

/** signIn navigates to the server's login route, back to returnTo. */
export function signIn(returnTo = '/'): void {
	window.location.href = `/auth/login?return_to=${encodeURIComponent(returnTo)}`
}

/** logout posts /auth/logout (the server checks Origin), then reloads so
 * the header and the create gate re-fetch me() from a clean slate. */
export async function logout(): Promise<void> {
	try {
		await fetch('/auth/logout', { method: 'POST', credentials: 'same-origin' })
	} catch {
		// The server may be unreachable; reload anyway so the UI recovers.
	}
	meState = null
	window.location.href = '/'
}
