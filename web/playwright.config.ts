import { mkdtempSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { defineConfig, devices } from '@playwright/test'

/** CROSS_BROWSER is the focused subset CI runs on Firefox and WebKit: the
 * risky flows (suite 1, Argon2id, X-Wing, files, QR, theme, CSP, a11y) plus
 * the brand, motion and clipboard regressions that only showed up outside
 * Chromium. */
const CROSS_BROWSER = [
	'secret.spec.ts',
	'request.spec.ts',
	'files.spec.ts',
	'large-files.spec.ts',
	'share.spec.ts',
	'theme.spec.ts',
	'csp.spec.ts',
	'a11y.spec.ts',
	'branding.spec.ts',
	'reduced-motion.spec.ts',
	'copy-outcome.spec.ts',
]

/** SEALBOX_E2E_BROWSERS selects the focused subset and SEALBOX_E2E_BROWSER
 * swaps the desktop engine, keeping the project name so the tests keep their
 * desktop layout and browser assumptions. The default run stays Chromium. */
const crossBrowser = process.env.SEALBOX_E2E_BROWSERS === '1'
const engine = process.env.SEALBOX_E2E_BROWSER
const desktopDevice =
	engine === 'firefox'
		? devices['Desktop Firefox']
		: engine === 'webkit'
			? devices['Desktop Safari']
			: devices['Desktop Chrome']

// Encrypted test blobs go to a throwaway directory, not the working tree.
const blobDir = mkdtempSync(join(tmpdir(), 'sealbox-e2e-blobs-'))

// End-to-end tests run against the real Go binary with the web UI embedded
// and the in-memory store (`just build` first). The block of ports below
// avoids clashing with a dev server on 8080, and SEALBOX_E2E_PORT moves the
// whole block so a second checkout can run this suite at the same time.
const port = Number(process.env.SEALBOX_E2E_PORT ?? 18091)
const apiPort = port
const oidcPort = port + 1
const authPort = port + 2
const githubPort = port + 3
const githubAuthPort = port + 4
const themeOffPort = port + 5
/** logoPort is an instance with no branding, so the sealbox lockup is the
 * header: the mark tests need both polarities of the default artwork. */
const logoPort = port + 6
/** lockedPort fixes the picker off and the instance preset to lacre, so the
 * lock test can prove a stored choice cannot override the env default. */
const lockedPort = port + 7
/** styleEnvPort is an unbranded instance whose env default style is material,
 * so the style tests can prove the configured default reaches a fresh browser. */
const styleEnvPort = port + 8
/** presetPort is an unbranded instance with the lacre preset and the picker
 * on, so a mode-only change can prove it keeps following the preset. */
const presetPort = port + 9
/** textOnlyPort is an instance with files off: no attach control anywhere. */
const textOnlyPort = port + 10
/** introFullPort and introOffPort serve the create page with SEALBOX_INTRO=full
 * and SEALBOX_INTRO=off; the default instance covers short. */
const introFullPort = port + 11
const introOffPort = port + 12
/** Metrics ride their own ports, one per instance. */
const metricsAddr = (servicePort: number) => `127.0.0.1:${servicePort + 1000}`

export default defineConfig({
	testDir: 'e2e',
	fullyParallel: true,
	retries: process.env.CI ? 1 : 0,
	// The CI runners have 3 CPUs; one worker per CPU keeps the crypto-heavy
	// request tests from starving each other into timeouts. Locally Playwright
	// picks half the cores.
	workers: process.env.CI ? 3 : undefined,
	// The theme walks and the download round trips are slower on Firefox and
	// WebKit; individual assertions keep their own shorter budgets.
	timeout: crossBrowser ? 120_000 : 30_000,
	use: {
		baseURL: `http://127.0.0.1:${apiPort}`,
		trace: 'retain-on-failure',
	},
	projects: [
		{
			name: 'chromium',
			use: { ...desktopDevice },
			testIgnore:
				/\b(auth|github|logo|preset-lock|text-only|theme-off|style|style-env|theme-preset)\.spec\.ts$/,
			...(crossBrowser ? { testMatch: CROSS_BROWSER } : {}),
		},
		{
			name: 'mobile',
			use: { ...devices['Pixel 7'] },
			// The second line runs once: retries, faults, dialogs and holds are the
			// same code at every width, and the shared controls get their taps in
			// the secret, request and details specs.
			testIgnore: [
				/\b(auth|github|logo|preset-lock|text-only|theme-off|style|style-env|theme-preset)\.spec\.ts$/,
				/\b(network|reveal-errors|delete-outcome|respond-retry|leave-guard)\.spec\.ts$/,
			],
		},
		{
			name: 'auth',
			use: {
				...desktopDevice,
				baseURL: `http://127.0.0.1:${authPort}`,
			},
			testMatch: 'auth.spec.ts',
		},
		{
			name: 'github',
			use: {
				...desktopDevice,
				baseURL: `http://127.0.0.1:${githubAuthPort}`,
			},
			testMatch: 'github.spec.ts',
		},
		{
			// An instance with no branding at all: the header is the sealbox
			// lockup in both themes.
			name: 'logo',
			use: {
				...desktopDevice,
				baseURL: `http://127.0.0.1:${logoPort}`,
			},
			testMatch: 'logo.spec.ts',
		},
		{
			// The same mark on a phone viewport: the header has room for the
			// lockup at 412 px and must not overflow.
			name: 'logo-mobile',
			use: { ...devices['Pixel 7'], baseURL: `http://127.0.0.1:${logoPort}` },
			testMatch: 'logo.spec.ts',
		},
		{
			// An instance whose colour is fixed: no theme picker.
			name: 'theme-off',
			use: {
				...desktopDevice,
				baseURL: `http://127.0.0.1:${themeOffPort}`,
			},
			testMatch: 'theme-off.spec.ts',
		},
		{
			// The picker is off and the env fixes the instance preset.
			name: 'preset-lock',
			use: {
				...desktopDevice,
				baseURL: `http://127.0.0.1:${lockedPort}`,
			},
			testMatch: 'preset-lock.spec.ts',
		},
		{
			// The unbranded default instance: neutral style by default.
			name: 'styles',
			use: {
				...desktopDevice,
				baseURL: `http://127.0.0.1:${logoPort}`,
			},
			testMatch: 'style.spec.ts',
		},
		{
			// The instance whose env default style is material.
			name: 'style-env',
			use: {
				...desktopDevice,
				baseURL: `http://127.0.0.1:${styleEnvPort}`,
			},
			testMatch: 'style-env.spec.ts',
		},
		{
			// The text-only instance: attach control and hint are absent.
			name: 'text-only',
			use: {
				...desktopDevice,
				baseURL: `http://127.0.0.1:${textOnlyPort}`,
			},
			testMatch: 'text-only.spec.ts',
		},
		{
			// The lacre preset instance with the picker on.
			name: 'theme-preset',
			use: {
				...desktopDevice,
				baseURL: `http://127.0.0.1:${presetPort}`,
			},
			testMatch: 'theme-preset.spec.ts',
		},
		{
			// An instance whose explainer is the full mode.
			name: 'intro-full',
			use: {
				...desktopDevice,
				baseURL: `http://127.0.0.1:${introFullPort}`,
			},
			testMatch: 'intro.spec.ts',
		},
		{
			// An instance with the explainer turned off.
			name: 'intro-off',
			use: {
				...desktopDevice,
				baseURL: `http://127.0.0.1:${introOffPort}`,
			},
			testMatch: 'intro.spec.ts',
		},
	],
	// webServer accepts an array: the fake OIDC provider, the fake GitHub
	// provider and the sealbox instances (auth off on the first port for the
	// existing suite, auth on via OIDC on the third for the auth project,
	// auth on via GitHub on the fifth for the github project). All start
	// before any test.
	webServer: [
		{
			command: 'bun run e2e/oidc-provider.ts',
			url: `http://127.0.0.1:${oidcPort}/.well-known/openid-configuration`,
			reuseExistingServer: !process.env.CI,
			env: { OIDC_PORT: String(oidcPort) },
		},
		{
			command: '../bin/sealbox',
			url: `http://127.0.0.1:${apiPort}/healthz`,
			reuseExistingServer: !process.env.CI,
			env: {
				SEALBOX_DEV: 'true',
				SEALBOX_ADDR: `127.0.0.1:${apiPort}`,
				SEALBOX_METRICS_ADDR: metricsAddr(apiPort),
				SEALBOX_SHUTDOWN_DRAIN: '0s',
				SEALBOX_BLOB_DIR: blobDir,
				SEALBOX_CREATE_PER_IP: '1000',
				SEALBOX_PENDING_PER_IP: '100',
				// The suite drives status, burn and reveal from one IP in a
				// few seconds: the 60/min metadata budget is for one person,
				// not for two projects of parallel tests.
				SEALBOX_META_PER_MINUTE: '10000',
				SEALBOX_CALLS_PER_MINUTE: '100000',
				// Branded instance for branding e2e tests
				SEALBOX_BRAND_NAME: 'Acme Corp',
				SEALBOX_BRAND_CSS: '../testdata/brand.css',
				SEALBOX_FOOTER_LINKS:
					'Privacy|https://acme.example/legal,Status|https://status.acme.example',
			},
		},
		{
			// The third sealbox instance turns the theme picker off and mounts
			// the green brand stylesheet, so the palette can only come from the
			// brand colour. It also brings the company logo and favicon, so the
			// default sealbox artwork is never served on this instance.
			command: '../bin/sealbox',
			url: `http://127.0.0.1:${themeOffPort}/healthz`,
			reuseExistingServer: !process.env.CI,
			env: {
				SEALBOX_DEV: 'true',
				SEALBOX_ADDR: `127.0.0.1:${themeOffPort}`,
				SEALBOX_METRICS_ADDR: metricsAddr(themeOffPort),
				SEALBOX_SHUTDOWN_DRAIN: '0s',
				SEALBOX_BLOB_DIR: blobDir,
				SEALBOX_CREATE_PER_IP: '1000',
				SEALBOX_PENDING_PER_IP: '100',
				SEALBOX_META_PER_MINUTE: '10000',
				SEALBOX_CALLS_PER_MINUTE: '100000',
				SEALBOX_BRAND_CSS: '../testdata/brand.css',
				SEALBOX_BRAND_LOGO: '../testdata/brand-logo.svg',
				SEALBOX_BRAND_FAVICON: '../testdata/brand-favicon.svg',
				SEALBOX_THEME_PICKER: 'false',
			},
		},
		{
			// The unbranded instance the mark tests run against.
			command: '../bin/sealbox',
			url: `http://127.0.0.1:${logoPort}/healthz`,
			reuseExistingServer: !process.env.CI,
			env: {
				SEALBOX_DEV: 'true',
				SEALBOX_ADDR: `127.0.0.1:${logoPort}`,
				SEALBOX_METRICS_ADDR: metricsAddr(logoPort),
				SEALBOX_SHUTDOWN_DRAIN: '0s',
				SEALBOX_BLOB_DIR: blobDir,
				SEALBOX_CREATE_PER_IP: '1000',
				SEALBOX_PENDING_PER_IP: '100',
				SEALBOX_META_PER_MINUTE: '10000',
				SEALBOX_CALLS_PER_MINUTE: '100000',
			},
		},
		{
			// The preset lock instance: picker off, env preset lacre, no brand CSS.
			command: '../bin/sealbox',
			url: `http://127.0.0.1:${lockedPort}/healthz`,
			reuseExistingServer: !process.env.CI,
			env: {
				SEALBOX_DEV: 'true',
				SEALBOX_ADDR: `127.0.0.1:${lockedPort}`,
				SEALBOX_METRICS_ADDR: metricsAddr(lockedPort),
				SEALBOX_SHUTDOWN_DRAIN: '0s',
				SEALBOX_BLOB_DIR: blobDir,
				SEALBOX_CREATE_PER_IP: '1000',
				SEALBOX_PENDING_PER_IP: '100',
				SEALBOX_META_PER_MINUTE: '10000',
				SEALBOX_CALLS_PER_MINUTE: '100000',
				SEALBOX_BRAND_PRESET: 'lacre',
				SEALBOX_THEME_PICKER: 'false',
				SEALBOX_THEME_STYLE: 'material',
			},
		},
		{
			// The instance whose env default style is material.
			command: '../bin/sealbox',
			url: `http://127.0.0.1:${styleEnvPort}/healthz`,
			reuseExistingServer: !process.env.CI,
			env: {
				SEALBOX_DEV: 'true',
				SEALBOX_ADDR: `127.0.0.1:${styleEnvPort}`,
				SEALBOX_METRICS_ADDR: metricsAddr(styleEnvPort),
				SEALBOX_SHUTDOWN_DRAIN: '0s',
				SEALBOX_BLOB_DIR: blobDir,
				SEALBOX_CREATE_PER_IP: '1000',
				SEALBOX_PENDING_PER_IP: '100',
				SEALBOX_META_PER_MINUTE: '10000',
				SEALBOX_CALLS_PER_MINUTE: '100000',
				SEALBOX_THEME_STYLE: 'material',
			},
		},
		{
			// The text-only instance: files off and no blob backend configured.
			command: '../bin/sealbox',
			url: `http://127.0.0.1:${textOnlyPort}/healthz`,
			reuseExistingServer: !process.env.CI,
			env: {
				SEALBOX_DEV: 'true',
				SEALBOX_ADDR: `127.0.0.1:${textOnlyPort}`,
				SEALBOX_METRICS_ADDR: metricsAddr(textOnlyPort),
				SEALBOX_SHUTDOWN_DRAIN: '0s',
				SEALBOX_CREATE_PER_IP: '1000',
				SEALBOX_PENDING_PER_IP: '100',
				SEALBOX_META_PER_MINUTE: '10000',
				SEALBOX_MAX_FILES: '0',
			},
		},
		{
			// The lacre preset instance with the picker on: mode-only changes
			// must keep following the instance preset after a reload.
			command: '../bin/sealbox',
			url: `http://127.0.0.1:${presetPort}/healthz`,
			reuseExistingServer: !process.env.CI,
			env: {
				SEALBOX_DEV: 'true',
				SEALBOX_ADDR: `127.0.0.1:${presetPort}`,
				SEALBOX_METRICS_ADDR: metricsAddr(presetPort),
				SEALBOX_SHUTDOWN_DRAIN: '0s',
				SEALBOX_BLOB_DIR: blobDir,
				SEALBOX_CREATE_PER_IP: '1000',
				SEALBOX_PENDING_PER_IP: '100',
				SEALBOX_META_PER_MINUTE: '10000',
				SEALBOX_CALLS_PER_MINUTE: '100000',
				SEALBOX_BRAND_PRESET: 'lacre',
			},
		},
		{
			// The instance that shows the full explainer below the create form.
			command: '../bin/sealbox',
			url: `http://127.0.0.1:${introFullPort}/healthz`,
			reuseExistingServer: !process.env.CI,
			env: {
				SEALBOX_DEV: 'true',
				SEALBOX_ADDR: `127.0.0.1:${introFullPort}`,
				SEALBOX_METRICS_ADDR: metricsAddr(introFullPort),
				SEALBOX_SHUTDOWN_DRAIN: '0s',
				SEALBOX_BLOB_DIR: blobDir,
				SEALBOX_CREATE_PER_IP: '1000',
				SEALBOX_PENDING_PER_IP: '100',
				SEALBOX_META_PER_MINUTE: '10000',
				SEALBOX_INTRO: 'full',
			},
		},
		{
			// The instance with the explainer turned off.
			command: '../bin/sealbox',
			url: `http://127.0.0.1:${introOffPort}/healthz`,
			reuseExistingServer: !process.env.CI,
			env: {
				SEALBOX_DEV: 'true',
				SEALBOX_ADDR: `127.0.0.1:${introOffPort}`,
				SEALBOX_METRICS_ADDR: metricsAddr(introOffPort),
				SEALBOX_SHUTDOWN_DRAIN: '0s',
				SEALBOX_BLOB_DIR: blobDir,
				SEALBOX_CREATE_PER_IP: '1000',
				SEALBOX_PENDING_PER_IP: '100',
				SEALBOX_META_PER_MINUTE: '10000',
				SEALBOX_INTRO: 'off',
			},
		},
		{
			command: 'bun run e2e/github-provider.ts',
			url: `http://127.0.0.1:${githubPort}/healthz`,
			reuseExistingServer: !process.env.CI,
			env: { GITHUB_PORT: String(githubPort) },
		},
		{
			command: '../bin/sealbox',
			url: `http://127.0.0.1:${authPort}/healthz`,
			reuseExistingServer: !process.env.CI,
			env: {
				SEALBOX_DEV: 'true',
				SEALBOX_ADDR: `127.0.0.1:${authPort}`,
				SEALBOX_METRICS_ADDR: metricsAddr(authPort),
				SEALBOX_SHUTDOWN_DRAIN: '0s',
				SEALBOX_BLOB_DIR: blobDir,
				SEALBOX_CREATE_PER_IP: '1000',
				SEALBOX_PENDING_PER_IP: '100',
				// The suite drives status, burn and reveal from one IP in a
				// few seconds: the 60/min metadata budget is for one person,
				// not for two projects of parallel tests.
				SEALBOX_META_PER_MINUTE: '10000',
				SEALBOX_CALLS_PER_MINUTE: '100000',
				SEALBOX_AUTH: 'oidc',
				SEALBOX_OIDC_ISSUER: `http://127.0.0.1:${oidcPort}`,
				SEALBOX_OIDC_CLIENT_ID: 'sealbox-e2e',
				SEALBOX_OIDC_CLIENT_SECRET: 'test-only-not-a-real-secret',
				SEALBOX_PUBLIC_URL: `http://127.0.0.1:${authPort}`,
				SEALBOX_SESSION_KEY: Buffer.from(
					'e2e-test-session-key-32-bytes!!!',
				).toString('base64'),
			},
		},
		{
			command: '../bin/sealbox',
			url: `http://127.0.0.1:${githubAuthPort}/healthz`,
			reuseExistingServer: !process.env.CI,
			env: {
				SEALBOX_DEV: 'true',
				SEALBOX_ADDR: `127.0.0.1:${githubAuthPort}`,
				SEALBOX_METRICS_ADDR: metricsAddr(githubAuthPort),
				SEALBOX_SHUTDOWN_DRAIN: '0s',
				SEALBOX_BLOB_DIR: blobDir,
				SEALBOX_CREATE_PER_IP: '1000',
				SEALBOX_PENDING_PER_IP: '100',
				// The suite drives status, burn and reveal from one IP in a
				// few seconds: the 60/min metadata budget is for one person,
				// not for two projects of parallel tests.
				SEALBOX_META_PER_MINUTE: '10000',
				SEALBOX_CALLS_PER_MINUTE: '100000',
				SEALBOX_AUTH: 'github',
				SEALBOX_GITHUB_CLIENT_ID: 'sealbox-e2e-gh',
				SEALBOX_GITHUB_CLIENT_SECRET: 'test-only-not-a-real-secret',
				SEALBOX_GITHUB_ORGS: 'e2e-acme',
				SEALBOX_GITHUB_URL: `http://127.0.0.1:${githubPort}`,
				SEALBOX_GITHUB_API_URL: `http://127.0.0.1:${githubPort}`,
				SEALBOX_PUBLIC_URL: `http://127.0.0.1:${githubAuthPort}`,
				SEALBOX_SESSION_KEY: Buffer.from(
					'e2e-test-session-key-32-bytes!!!',
				).toString('base64'),
			},
		},
	],
})
