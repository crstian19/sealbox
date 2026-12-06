// Minimal OIDC provider for the auth e2e project. Started by Playwright
// webServer (oidc-server project) before the tests run.
//
// Endpoints:
//   /.well-known/openid-configuration  discovery document
//   /jwks.json                         public keys (one RSA key, kid=oidc-test)
//   /authorize                         redirects straight back with a code
//   /token                             issues an RS256 ID token
//
// The ID token carries email_verified true and echoes the nonce from the
// authorize request, so sealbox's callback accepts it. The token endpoint
// accepts both form bodies and Basic-auth client credentials.

import crypto from 'node:crypto'
import http from 'node:http'
import type { AddressInfo } from 'node:net'

const EMAIL = process.env.OIDC_EMAIL ?? 'user@acme.example'
const CLIENT_ID = process.env.OIDC_CLIENT_ID ?? 'sealbox-e2e'
const PORT = Number(process.env.OIDC_PORT ?? '18092')

// One RSA key for the whole run; JWKS and token signing share it.
const keyPair = crypto.generateKeyPairSync('rsa', {
	modulusLength: 2048,
	publicKeyEncoding: { type: 'spki', format: 'pem' },
	privateKeyEncoding: { type: 'pkcs8', format: 'pem' },
})
const KID = 'oidc-test'

function jwks(): string {
	const pub = crypto
		.createPublicKey(keyPair.publicKey)
		.export({ format: 'jwk' })
	return JSON.stringify({
		keys: [{ ...pub, kid: KID, alg: 'RS256', use: 'sig' }],
	})
}

interface Flow {
	redirect: string
	nonce: string
}
const flows = new Map<string, Flow>()

function signIdToken(claims: Record<string, unknown>): string {
	const header = { alg: 'RS256', kid: KID, typ: 'JWT' }
	const b64 = (o: unknown) =>
		Buffer.from(JSON.stringify(o)).toString('base64url')
	const input = `${b64(header)}.${b64(claims)}`
	const sig = crypto.sign('RSA-SHA256', Buffer.from(input), keyPair.privateKey)
	return `${input}.${Buffer.from(sig).toString('base64url')}`
}

const server = http.createServer((req, res) => {
	const url = new URL(req.url ?? '/', `http://127.0.0.1:${PORT}`)
	const base = `http://127.0.0.1:${PORT}`
	const json = (status: number, body: unknown) => {
		res.writeHead(status, { 'Content-Type': 'application/json' })
		res.end(JSON.stringify(body))
	}

	if (url.pathname === '/.well-known/openid-configuration') {
		return json(200, {
			issuer: base,
			authorization_endpoint: `${base}/authorize`,
			token_endpoint: `${base}/token`,
			jwks_uri: `${base}/jwks.json`,
			response_types_supported: ['code'],
			subject_types_supported: ['public'],
			id_token_signing_alg_values_supported: ['RS256'],
			code_challenge_methods_supported: ['S256'],
			scopes_supported: ['openid', 'email', 'profile'],
		})
	}

	if (url.pathname === '/jwks.json') return json(200, JSON.parse(jwks()))

	if (url.pathname === '/authorize') {
		const state = url.searchParams.get('state') ?? ''
		const redirect = url.searchParams.get('redirect_uri') ?? ''
		const nonce = url.searchParams.get('nonce') ?? ''
		if (!state || !redirect) {
			res.writeHead(400, { 'Content-Type': 'text/plain' })
			return res.end('missing state or redirect_uri')
		}
		const code = `code-${state}`
		flows.set(code, { redirect, nonce })
		res.writeHead(302, { Location: `${redirect}?code=${code}&state=${state}` })
		return res.end()
	}

	if (url.pathname === '/token') {
		let body = ''
		req.on('data', (chunk: Buffer) => (body += chunk))
		req.on('end', () => {
			const form = new URLSearchParams(body)
			// go-oidc sends client credentials as Basic auth; also accept
			// client_id in the form for other clients.
			let clientId = form.get('client_id') ?? ''
			if (!clientId) {
				const auth = req.headers.authorization ?? ''
				if (auth.startsWith('Basic ')) {
					clientId = Buffer.from(auth.slice(6), 'base64')
						.toString()
						.split(':')[0]
				}
			}
			const code = form.get('code') ?? ''
			const flow = flows.get(code)
			if (!flow) {
				return json(401, {
					error: 'invalid_grant',
					error_description: 'unknown code',
				})
			}
			if (
				flow.redirect &&
				form.get('redirect_uri') &&
				form.get('redirect_uri') !== flow.redirect
			) {
				return json(401, {
					error: 'invalid_grant',
					error_description: 'redirect_uri mismatch',
				})
			}
			if (!form.get('code_verifier')) {
				return json(401, {
					error: 'invalid_request',
					error_description: 'missing code_verifier',
				})
			}

			const now = Math.floor(Date.now() / 1000)
			const idToken = signIdToken({
				iss: base,
				sub: 'e2e-subject',
				aud: clientId || CLIENT_ID,
				exp: now + 3600,
				iat: now,
				email: EMAIL,
				email_verified: true,
				nonce: flow.nonce,
			})
			return json(200, {
				access_token: 'e2e-access-token',
				token_type: 'Bearer',
				id_token: idToken,
			})
		})
		return
	}

	res.writeHead(404, { 'Content-Type': 'text/plain' })
	res.end()
})

server.listen(PORT, '127.0.0.1', () => {
	const addr = server.address() as AddressInfo
	console.log(`oidc provider listening on http://127.0.0.1:${addr.port}`)
})

process.on('SIGTERM', () => server.close(() => process.exit(0)))
process.on('SIGINT', () => server.close(() => process.exit(0)))
