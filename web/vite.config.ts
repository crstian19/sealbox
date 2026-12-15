import adapter from '@sveltejs/adapter-static'
import { sveltekit } from '@sveltejs/kit/vite'
import tailwindcss from '@tailwindcss/vite'
import { defineConfig } from 'vite'

// Where the dev server sends /api. The default matches `just dev`;
// SEALBOX_API_URL points `bun run dev` at any other Go server (another port,
// another checkout) without touching the code.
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
			//
			// Styles: stylesheets come only from this origin or the hashed
			// style blocks SvelteKit emits; the inline style attributes that
			// remain (layout display: contents and the SVG fill) are allowed by
			// style-src-attr alone, so a script cannot inject a <style> element.
			//
			// Trusted Types (require-trusted-types-for and the policy allowlist)
			// is the other half and it is not here: a meta tag cannot carry the
			// report-only variant used to list the sinks, so web/embed.go sends
			// it as a header on the shell and web/embed_test.go pins the value.
			csp: {
				mode: 'hash',
				directives: {
					'default-src': ['self'],
					'script-src': ['self', 'wasm-unsafe-eval'],
					'style-src': ['self'],
					'style-src-attr': ['unsafe-inline'],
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
