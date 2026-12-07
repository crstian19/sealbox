import { mkdtempSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { defineConfig, devices } from '@playwright/test'

// Encrypted test blobs go to a throwaway directory, not the working tree.
const blobDir = mkdtempSync(join(tmpdir(), 'sealbox-e2e-blobs-'))

// End-to-end tests run against the real Go binary with the web UI embedded
// and the in-memory store (`just build` first). Port 18091 avoids clashing
// with a dev server on 8080.
export default defineConfig({
	testDir: 'e2e',
	fullyParallel: true,
	retries: process.env.CI ? 1 : 0,
	use: {
		baseURL: 'http://127.0.0.1:18091',
		trace: 'retain-on-failure',
	},
	projects: [
		{ name: 'chromium', use: { ...devices['Desktop Chrome'] } },
		{ name: 'mobile', use: { ...devices['Pixel 7'] } },
	],
	webServer: {
		command: '../bin/sealbox',
		url: 'http://127.0.0.1:18091/healthz',
		reuseExistingServer: !process.env.CI,
		env: {
			SEALBOX_DEV: 'true',
			SEALBOX_ADDR: '127.0.0.1:18091',
			SEALBOX_METRICS_ADDR: '127.0.0.1:19091',
			SEALBOX_SHUTDOWN_DRAIN: '0s',
			SEALBOX_BLOB_DIR: blobDir,
			SEALBOX_CREATE_PER_IP: '1000',
			SEALBOX_PENDING_PER_IP: '100',
			// Branded instance for branding e2e tests
			SEALBOX_BRAND_NAME: 'Acme Corp',
			SEALBOX_BRAND_CSS: '../testdata/brand.css',
			SEALBOX_FOOTER_LINKS:
				'Privacy|https://acme.example/legal,Status|https://status.acme.example',
		},
	},
})
