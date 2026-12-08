import { sveltekit } from '@sveltejs/kit/vite'
import { defineConfig } from 'vitest/config'

export default defineConfig({
	plugins: [sveltekit()],
	test: {
		include: ['src/**/*.{test,spec}.{js,ts}'],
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
