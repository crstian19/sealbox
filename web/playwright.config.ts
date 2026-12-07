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
		{
			name: 'chromium',
			use: { ...devices['Desktop Chrome'] },
			testIgnore: /\b(auth|github)\.spec\.ts$/,
		},
		{
			name: 'mobile',
			use: { ...devices['Pixel 7'] },
			testIgnore: /\b(auth|github)\.spec\.ts$/,
		},
		{
			name: 'auth',
			use: { ...devices['Desktop Chrome'], baseURL: 'http://127.0.0.1:18093' },
			testMatch: 'auth.spec.ts',
		},
		{
			name: 'github',
			use: { ...devices['Desktop Chrome'], baseURL: 'http://127.0.0.1:18095' },
			testMatch: 'github.spec.ts',
		},
	],
	// webServer accepts an array: the fake OIDC provider, the fake GitHub
	// provider and the sealbox instances (auth off on 18091 for the existing
	// suite, auth on via OIDC on 18093 for the auth project, auth on via
	// GitHub on 18095 for the github project). All start before any test.
	webServer: [
		{
			command: 'bun run e2e/oidc-provider.ts',
			url: 'http://127.0.0.1:18092/.well-known/openid-configuration',
			reuseExistingServer: !process.env.CI,
			env: { OIDC_PORT: '18092' },
		},
		{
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
		{
			command: 'bun run e2e/github-provider.ts',
			url: 'http://127.0.0.1:18094/healthz',
			reuseExistingServer: !process.env.CI,
			env: { GITHUB_PORT: '18094' },
		},
		{
			command: '../bin/sealbox',
			url: 'http://127.0.0.1:18093/healthz',
			reuseExistingServer: !process.env.CI,
			env: {
				SEALBOX_DEV: 'true',
				SEALBOX_ADDR: '127.0.0.1:18093',
				SEALBOX_METRICS_ADDR: '127.0.0.1:19093',
				SEALBOX_SHUTDOWN_DRAIN: '0s',
				SEALBOX_BLOB_DIR: blobDir,
				SEALBOX_CREATE_PER_IP: '1000',
				SEALBOX_PENDING_PER_IP: '100',
				SEALBOX_AUTH: 'oidc',
				SEALBOX_OIDC_ISSUER: 'http://127.0.0.1:18092',
				SEALBOX_OIDC_CLIENT_ID: 'sealbox-e2e',
				SEALBOX_OIDC_CLIENT_SECRET: 'test-only-not-a-real-secret',
				SEALBOX_PUBLIC_URL: 'http://127.0.0.1:18093',
				SEALBOX_SESSION_KEY: Buffer.from(
					'e2e-test-session-key-32-bytes!!!',
				).toString('base64'),
			},
		},
		{
			command: '../bin/sealbox',
			url: 'http://127.0.0.1:18095/healthz',
			reuseExistingServer: !process.env.CI,
			env: {
				SEALBOX_DEV: 'true',
				SEALBOX_ADDR: '127.0.0.1:18095',
				SEALBOX_METRICS_ADDR: '127.0.0.1:19095',
				SEALBOX_SHUTDOWN_DRAIN: '0s',
				SEALBOX_BLOB_DIR: blobDir,
				SEALBOX_CREATE_PER_IP: '1000',
				SEALBOX_PENDING_PER_IP: '100',
				SEALBOX_AUTH: 'github',
				SEALBOX_GITHUB_CLIENT_ID: 'sealbox-e2e-gh',
				SEALBOX_GITHUB_CLIENT_SECRET: 'test-only-not-a-real-secret',
				SEALBOX_GITHUB_ORGS: 'e2e-acme',
				SEALBOX_GITHUB_URL: 'http://127.0.0.1:18094',
				SEALBOX_GITHUB_API_URL: 'http://127.0.0.1:18094',
				SEALBOX_PUBLIC_URL: 'http://127.0.0.1:18095',
				SEALBOX_SESSION_KEY: Buffer.from(
					'e2e-test-session-key-32-bytes!!!',
				).toString('base64'),
			},
		},
	],
})
