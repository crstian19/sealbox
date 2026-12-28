import adapter from '@sveltejs/adapter-static'
import { sveltekit } from '@sveltejs/kit/vite'
import tailwindcss from '@tailwindcss/vite'
import { defineConfig, lazyPlugins } from 'vite-plus'

// Where the dev server sends /api. The default matches `just dev`;
// SEALBOX_API_URL points `bun run dev` at any other Go server (another port,
// another checkout) without touching the code.
const apiTarget = process.env.SEALBOX_API_URL ?? 'http://127.0.0.1:8080'

export default defineConfig({
	fmt: {
		useTabs: true,
		singleQuote: true,
		semi: false,
		printWidth: 80,
		// Off by default: without it .svelte files are skipped in silence.
		svelte: true,
		sortPackageJson: false,
	},
	lint: {
		jsPlugins: [{ name: 'vite-plus', specifier: 'vite-plus/oxlint-plugin' }],
		rules: {
			'vite-plus/prefer-vite-plus-imports': 'error',
			'typescript/no-non-null-assertion': 'error',
			// Spreading a string to walk its code points is what we want.
			'typescript/no-misused-spread': 'off',
			'no-restricted-globals': [
				'error',
				{
					name: '$effect',
					message:
						'Derive values with $derived. For DOM or third-party sync use an attachment ({@attach}) or an event handler. If an effect is really needed, add an oxlint-disable-next-line with the reason.',
				},
			],
		},
		overrides: [
			{
				// No tsconfig covers this folder yet, so rules that need the type
				// of a value only see `any` here.
				files: ['e2e/**'],
				rules: {
					'typescript/no-base-to-string': 'off',
					'typescript/no-redundant-type-constituents': 'off',
					'typescript/restrict-template-expressions': 'off',
				},
			},
		],
		// svelte-check owns type errors: it also reads the templates.
		options: {
			typeAware: true,
			typeCheck: false,
			denyWarnings: true,
			reportUnusedDisableDirectives: 'error',
		},
	},
	plugins: lazyPlugins(() => [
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
	]),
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
