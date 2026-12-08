import { mkdtempSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { defineConfig, devices } from '@playwright/test'

// Screenshots of the three visual directions (web/src/lib/directions).
//
// A direction is only honoured by a development build, so this config runs
// the Vite dev server in front of the Go binary instead of the usual
// Playwright webServer block: the SPA is served by Vite (dev mode, where
// ?direction=a|b|c applies) and /api is proxied to the Go server below.
//
//   SEALBOX_SCREENSHOTS=1 bunx playwright test --config=playwright.directions.config.ts
//
// The shots land in /tmp/sealbox/directions/<a|b|c>/.
// A block of its own, away from the main suite's 1809x block: these ports
// must not collide with a suite run from another checkout.
const apiPort = Number(process.env.SEALBOX_DIRECTIONS_API_PORT ?? 18591)
const devPort = apiPort + 10
const blobDir = mkdtempSync(join(tmpdir(), 'sealbox-directions-blobs-'))
const apiURL = `http://127.0.0.1:${apiPort}`
const devURL = `http://127.0.0.1:${devPort}`

export default defineConfig({
	testDir: 'e2e',
	testMatch: 'directions.spec.ts',
	// One direction at a time: each walk creates real secrets on one server.
	fullyParallel: false,
	workers: 1,
	reporter: 'line',
	use: {
		baseURL: devURL,
		trace: 'off',
		video: 'off',
	},
	projects: [{ name: 'chromium', use: { ...devices['Desktop Chrome'] } }],
	webServer: [
		{
			command: '../bin/sealbox',
			url: `${apiURL}/healthz`,
			reuseExistingServer: false,
			env: {
				SEALBOX_DEV: 'true',
				SEALBOX_ADDR: `127.0.0.1:${apiPort}`,
				SEALBOX_METRICS_ADDR: `127.0.0.1:${apiPort + 1000}`,
				SEALBOX_SHUTDOWN_DRAIN: '0s',
				SEALBOX_BLOB_DIR: blobDir,
				SEALBOX_CREATE_PER_IP: '1000',
				SEALBOX_PENDING_PER_IP: '100',
				SEALBOX_META_PER_MINUTE: '10000',
			},
		},
		{
			// --bypass-lock: another Vite dev server of this project (the usual
			// `just dev`) must not block a screenshot run on its own port.
			command: `bun run dev --host 127.0.0.1 --port ${devPort} --strictPort --bypass-lock`,
			url: devURL,
			reuseExistingServer: false,
			env: { SEALBOX_API_URL: apiURL },
		},
	],
})
