import adapter from '@sveltejs/adapter-static'
import { sveltekit } from '@sveltejs/kit/vite'
import tailwindcss from '@tailwindcss/vite'
import { defineConfig } from 'vite'

// Where the dev server sends /api. The default matches `just dev`; the
// direction screenshots start their own server on a free port and point
// SEALBOX_API_URL at it, so they never touch a running dev server.
const apiTarget = process.env.SEALBOX_API_URL ?? 'http://127.0.0.1:8080'

export default defineConfig({
	plugins: [
		tailwindcss(),
		sveltekit({
			compilerOptions: {
				// Svelte 5: every component compiles with runes
				runes: true,
			},
			adapter: adapter({
				pages: 'build',
				assets: 'build',
				fallback: 'index.html',
				precompress: false,
				strict: true,
			}),
			// Strict CSP: scripts only from this origin or by
			// hash; WebAssembly is needed for Argon2id (hash-wasm); no third
			// parties anywhere. frame-ancestors is set by the server header.
			csp: {
				mode: 'hash',
				directives: {
					'default-src': ['self'],
					'script-src': ['self', 'wasm-unsafe-eval'],
					'style-src': ['self', 'unsafe-inline'],
					'img-src': ['self', 'data:'],
					'font-src': ['self'],
					'connect-src': ['self'],
					'form-action': ['self'],
					'base-uri': ['none'],
					'object-src': ['none'],
				},
			},
		}),
	],
	build: {
		outDir: 'build',
	},
	server: {
		proxy: {
			'/api': apiTarget,
			'/healthz': apiTarget,
			'/readyz': apiTarget,
			'/brand': apiTarget,
			'/brand.css': apiTarget,
			'/branding.json': apiTarget,
		},
	},
})
