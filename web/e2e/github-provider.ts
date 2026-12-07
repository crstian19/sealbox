// Minimal GitHub OAuth2 provider for the github e2e project. Started by
// Playwright webServer (github-provider project) before the tests run.
//
// Endpoints (both the web service and the API share this server, like a
// single GitHub instance):
//   /login/oauth/authorize        browsed by the test browser
//   /login/oauth/access_token     called by the sealbox server (JSON body)
//   /user, /user/emails           called by the sealbox server
//   /user/memberships/orgs/{org}  called by the sealbox server
//
// Two fake users live behind the same endpoints: the active member is the
// default, a test makes the browser send the "gh_user=outsider" cookie
// (cookies are not port-scoped, but the sealbox never reads it) to play the
// user whose membership is pending.

const PORT = Number(process.env.GITHUB_PORT ?? '18094')
const CLIENT_ID = process.env.GITHUB_CLIENT_ID ?? 'sealbox-e2e-gh'
const CLIENT_SECRET =
	process.env.GITHUB_CLIENT_SECRET ?? 'test-only-not-a-real-secret'
const ORG = process.env.GITHUB_E2E_ORG ?? 'e2e-acme'

interface FakeUser {
	login: string
	id: number
	email: string
	// Whether this user's membership of ORG ends in state "active".
	member: boolean
}

const MEMBER: FakeUser = {
	login: 'octo-e2e-member',
	id: 1001,
	email: 'member@e2e.example',
	member: true,
}
const OUTSIDER: FakeUser = {
	login: 'octo-e2e-outsider',
	id: 2002,
	email: 'outsider@e2e.example',
	member: false,
}

function user(c: string | null): FakeUser {
	return c === 'outsider' ? OUTSIDER : MEMBER
}

// Codes issued by /authorize, redeemed once at /login/oauth/access_token.
interface Flow {
	redirect: string
	user: FakeUser
}
const flows = new Map<string, Flow>()
// Access tokens issued at the token endpoint, mapped back to the user.
const tokens = new Map<string, FakeUser>()

const server = Bun.serve({
	port: PORT,
	hostname: '127.0.0.1',
	fetch(req) {
		const url = new URL(req.url)
		const json = (status: number, body: unknown) =>
			new Response(JSON.stringify(body), {
				status,
				headers: { 'Content-Type': 'application/json' },
			})

		if (url.pathname === '/healthz') {
			return new Response('ok')
		}

		if (url.pathname === '/login/oauth/authorize') {
			const clientId = url.searchParams.get('client_id') ?? ''
			const state = url.searchParams.get('state') ?? ''
			const redirect = url.searchParams.get('redirect_uri') ?? ''
			if (clientId !== CLIENT_ID || !state || !redirect) {
				return new Response('bad authorize request', { status: 400 })
			}
			const code = `gh-code-${state.slice(0, 16)}`
			flows.set(code, { redirect, user: user(cookie(req)) })
			return Response.redirect(`${redirect}?code=${code}&state=${state}`, 302)
		}

		if (url.pathname === '/login/oauth/access_token') {
			return req.json().then((body) => {
				const form = body as {
					client_id?: string
					client_secret?: string
					code?: string
					redirect_uri?: string
					code_verifier?: string
				}
				if (
					form.client_id !== CLIENT_ID ||
					form.client_secret !== CLIENT_SECRET
				) {
					return json(401, { error: 'bad_verification_code' })
				}
				const flow = flows.get(form.code ?? '')
				if (!flow || form.redirect_uri !== flow.redirect) {
					return json(401, {
						error: 'invalid_grant',
						error_description: 'unknown code',
					})
				}
				// PKCE: the sealbox always sends the S256 verifier for this flow.
				if (!form.code_verifier) {
					return json(401, { error: 'invalid_request' })
				}
				flows.delete(form.code ?? '')
				const access = `gh-token-${crypto.randomUUID()}`
				tokens.set(access, flow.user)
				return json(200, { access_token: access, token_type: 'Bearer' })
			})
		}

		const tok = bearer(req)
		const who = tok ? tokens.get(tok) : undefined
		if (!who) return json(401, { message: 'Requires authentication' })

		if (url.pathname === '/user') {
			return json(200, { login: who.login, id: who.id })
		}

		if (url.pathname === '/user/emails') {
			return json(200, [{ email: who.email, primary: true, verified: true }])
		}

		const m = url.pathname.match(/^\/user\/memberships\/orgs\/([^/]+)$/)
		if (m) {
			const org = decodeURIComponent(m[1])
			if (org !== ORG) return json(404, { message: 'Not Found' })
			// The non-member still has a membership row: state "pending"
			// instead of "active", so the state check (not just the 404
			// path) is exercised.
			return json(200, { state: who.member ? 'active' : 'pending' })
		}

		return new Response('not found', { status: 404 })
	},
})

function cookie(req: Request): string | null {
	const header = req.headers.get('cookie') ?? ''
	for (const part of header.split(';')) {
		const [name, value] = part.trim().split('=')
		if (name === 'gh_user') return value
	}
	return null
}

function bearer(req: Request): string | null {
	const auth = req.headers.get('authorization') ?? ''
	return auth.startsWith('Bearer ') ? auth.slice(7) : null
}

console.log(`github provider listening on http://127.0.0.1:${server.port}`)
process.on('SIGTERM', () => server.stop(true))
process.on('SIGINT', () => server.stop(true))
