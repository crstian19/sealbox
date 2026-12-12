import { sveltekit } from '@sveltejs/kit/vite'
import { defineConfig } from 'vitest/config'

export default defineConfig({
	plugins: [sveltekit()],
	test: {
		include: ['src/**/*.{test,spec}.{js,ts}'],
		// A run that stops making progress must fail on the test that stopped
		// it instead of sitting there until the CI job times out (todo R6).
		// The slowest real tests are the stream vectors and the theme property
		// tests, at about a second each, so 20 s is a 20x margin, not a race.
		testTimeout: 20_000,
		hookTimeout: 20_000,
		// A worker that keeps a handle open (a timer, a stream nobody reads)
		// blocks the run after its last test; this bounds that wait.
		teardownTimeout: 10_000,
		// CI sets CI=true. There the verbose reporter prints every test as it
		// starts, so the last line of a hung log names the test still running;
		// a local run keeps the compact reporter.
		reporters: process.env.CI ? ['verbose'] : ['default'],
		server: {
			deps: {
				// material-color-utilities 0.4.0 ships ESM with two
				// extensionless relative imports (dynamiccolor/color_spec_2025
				// and scheme/scheme_tonal_spot). Node refuses them, Vite
				// resolves them, so the package is processed instead of
				// handed to Node.
				inline: ['@material/material-color-utilities'],
			},
		},
	},
})
