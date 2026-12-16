import { execFileSync, spawnSync } from 'node:child_process'
import { randomBytes } from 'node:crypto'
import { mkdirSync, readdirSync, readFileSync, writeFileSync } from 'node:fs'
import { join, resolve } from 'node:path'
import { expect, type Page, test } from './fixtures.ts'
import { touchTap } from './touch.ts'

// Interop between the Go CLI and the browser client (spec §7): a secret or a
// request produced by one client must open in the other. Both flows run
// against the real server the suite started, so the API and the links are
// real.
//
// The CLI is built once per file, so this file runs serially in one worker
// instead of one worker per test. `just build` already produces the binary;
// building here keeps `bunx playwright test` self-sufficient.

test.describe.configure({ mode: 'serial' })

// Playwright runs from web/, so the repository root is one level up.
const repoRoot = resolve(process.cwd(), '..')
const cliBin = resolve(repoRoot, 'bin/sealbox-cli')
// The suite's own server: the CLI talks to whichever port it listens on.
let server = 'http://127.0.0.1:18091'

test.beforeAll(() => {
	const base = test.info().project.use.baseURL
	if (base) server = new URL(base).origin
	execFileSync(
		'go',
		['build', '-trimpath', '-o', cliBin, './cmd/sealbox-cli'],
		{ cwd: repoRoot, stdio: 'inherit' },
	)
})

/** run runs the CLI and returns both streams; it fails the test on error. */
function run(args: string[], input = ''): { stdout: string; stderr: string } {
	const r = spawnSync(cliBin, args, { input, encoding: 'utf8' })
	if (r.status !== 0) {
		throw new Error(
			`sealbox-cli ${args.join(' ')} exited ${r.status}: ${r.stderr}`,
		)
	}
	return { stdout: r.stdout, stderr: r.stderr }
}

/** createInBrowser shares a text secret through the UI and returns its link. */
async function createInBrowser(page: Page, text: string): Promise<string> {
	await page.goto('/')
	return createFromForm(page, text)
}

/** createFromForm is createInBrowser on a form that may hold files already. */
async function createFromForm(page: Page, text: string): Promise<string> {
	await page.getByLabel('Secret', { exact: true }).fill(text)
	await touchTap(page.getByRole('button', { name: 'Create link' }))
	await expect(
		page.getByRole('heading', { name: 'Your link is ready' }),
	).toBeVisible()
	return page.locator('#link').inputValue()
}

test('a secret shared by the CLI reveals in the browser', async ({ page }) => {
	const secret = 'cli-to-browser: Hk7!vR2#pLq9 <b>not html</b>'
	const { stdout } = run(['share', '--server', server, '--text', secret])
	const link = stdout.trim()
	expect(link).toMatch(/\/s\/[A-Za-z0-9_-]{22}#1\.[A-Za-z0-9_-]{43}$/)

	await page.goto(link)
	await touchTap(page.getByRole('button', { name: 'Reveal secret' }))
	await expect(page.locator('.secret-box .real')).toHaveText(secret)
})

test('a secret shared in the browser opens with the CLI', async ({ page }) => {
	const secret = 'browser-to-cli: ñandú 🦭'
	const link = await createInBrowser(page, secret)

	// Nothing but the secret on stdout, byte for byte.
	const { stdout } = run(['open', link])
	expect(stdout).toBe(secret)
})

// More than one 1 MiB chunk, so both stream implementations meet on a middle
// chunk and on the last one.
const twoChunks = () => randomBytes(1024 * 1024 + 4321)

test('files shared by the CLI download in the browser', async ({ page }) => {
	const dir = test.info().outputPath('send')
	mkdirSync(dir)
	const big = twoChunks()
	writeFileSync(join(dir, 'big.bin'), big)
	writeFileSync(join(dir, 'empty.txt'), '')
	const { stdout } = run([
		'share',
		'--server',
		server,
		'--file',
		join(dir, 'big.bin'),
		'--file',
		join(dir, 'empty.txt'),
		'--text',
		'two files from a terminal',
	])

	await page.goto(stdout.trim())
	await touchTap(page.getByRole('button', { name: 'Reveal secret' }))
	await expect(page.locator('.secret-box .real')).toHaveText(
		'two files from a terminal',
	)
	for (const [name, want] of [
		['big.bin', big],
		['empty.txt', Buffer.alloc(0)],
	] as const) {
		const download = page.waitForEvent('download')
		await touchTap(page.getByRole('button', { name: `Download ${name}` }))
		const got = readFileSync(await (await download).path())
		expect(got.equals(want)).toBe(true)
	}
})

test('files shared in the browser are saved by the CLI', async ({ page }) => {
	const big = twoChunks()
	await page.goto('/')
	await expect(page.getByRole('button', { name: 'Add files' })).toBeVisible()
	await page.locator('#attach-input').setInputFiles([
		{ name: 'big.bin', mimeType: 'application/octet-stream', buffer: big },
		{ name: 'ñandú 🦭.txt', mimeType: 'text/plain', buffer: Buffer.from('x') },
	])
	const link = await createFromForm(page, 'two files from a browser')

	const dir = test.info().outputPath('received')
	mkdirSync(dir, { mode: 0o700 })
	const { stdout } = run(['open', '--output-dir', dir, link])
	expect(stdout).toBe('')
	expect(readdirSync(dir).sort()).toEqual([
		'big.bin',
		'note.txt',
		'ñandú 🦭.txt',
	])
	expect(readFileSync(join(dir, 'big.bin')).equals(big)).toBe(true)
	expect(readFileSync(join(dir, 'ñandú 🦭.txt'), 'utf8')).toBe('x')
	expect(readFileSync(join(dir, 'note.txt'), 'utf8')).toBe(
		'two files from a browser',
	)
})

test('a request from the browser is answered by the CLI', async ({ page }) => {
	await page.goto('/request')
	await touchTap(page.getByRole('button', { name: 'Create request' }))
	await expect(
		page.getByRole('heading', {
			name: 'How long should the request stay open?',
		}),
	).toBeVisible()
	await touchTap(page.getByRole('button', { name: 'Create the links' }))
	await expect(
		page.getByRole('heading', { name: 'Your request links are ready' }),
	).toBeVisible()
	const publicLink = await page.locator('#req-public').inputValue()
	const privateLink = await page.locator('#req-private').inputValue()

	const answer = 'an answer from the CLI'
	run(['respond', publicLink], answer)

	await page.goto(privateLink)
	await touchTap(page.getByRole('button', { name: 'Open the answer' }))
	await expect(page.locator('.answer-box .real')).toHaveText(answer)
})

test('a request from the CLI is answered in the browser and read by the CLI', async ({
	page,
}) => {
	// The public link is stdout; the private link is the capability that only
	// this machine has, so it goes to stderr next to its warning.
	const { stdout, stderr } = run(['request', '--server', server])
	const publicLink = stdout.trim()
	const privateLink = stderr
		.split('\n')
		.map((line) => line.trim())
		.find((line) => line.includes('/open#2.'))
	expect(publicLink).toMatch(
		/\/r\/[A-Za-z0-9_-]{22}#2\.[A-Za-z0-9_-]{43}\.[A-Za-z0-9_-]{43}$/,
	)
	expect(privateLink).toBeDefined()

	const answer = 'answered in the browser'
	await page.goto(publicLink ?? '')
	await page.getByLabel('Secret', { exact: true }).fill(answer)
	await touchTap(page.getByRole('button', { name: 'Send response' }))
	await expect(page.getByRole('heading', { name: 'Sent' })).toBeVisible()

	const { stdout: got } = run(['answer', privateLink ?? ''])
	expect(got).toBe(answer)
})

test('files in a request from the browser are answered by the CLI and downloaded in the browser', async ({
	page,
}) => {
	test.slow()
	await page.goto('/request')
	await touchTap(page.getByRole('button', { name: 'Create request' }))
	await expect(
		page.getByRole('heading', {
			name: 'How long should the request stay open?',
		}),
	).toBeVisible()
	await touchTap(page.getByRole('button', { name: 'Create the links' }))
	await expect(
		page.getByRole('heading', { name: 'Your request links are ready' }),
	).toBeVisible()
	const publicLink = await page.locator('#req-public').inputValue()
	const privateLink = await page.locator('#req-private').inputValue()

	const dir = test.info().outputPath('send-response')
	mkdirSync(dir)
	const big = twoChunks()
	writeFileSync(join(dir, 'big.bin'), big)
	writeFileSync(join(dir, 'empty.txt'), '')
	const { stdout, stderr } = run([
		'respond',
		'--server',
		server,
		'--file',
		join(dir, 'big.bin'),
		'--file',
		join(dir, 'empty.txt'),
		'--text',
		'two files from a terminal',
		publicLink,
	])
	expect(stdout).toBe('')
	expect(stderr).toContain('2, with a note')

	await page.goto(privateLink)
	await touchTap(page.getByRole('button', { name: 'Open the answer' }))
	await expect(page.locator('.answer-box .real')).toHaveText(
		'two files from a terminal',
	)
	for (const [name, want] of [
		['big.bin', big],
		['empty.txt', Buffer.alloc(0)],
	] as const) {
		const download = page.waitForEvent('download')
		await touchTap(page.getByRole('button', { name: `Download ${name}` }))
		const got = readFileSync(await (await download).path())
		expect(got.equals(want)).toBe(true)
	}
})

test('files in a request from the CLI are answered in the browser and saved by the CLI', async ({
	page,
}) => {
	test.slow()
	const { stdout, stderr } = run(['request', '--server', server])
	const publicLink = stdout.trim()
	const privateLink = stderr
		.split('\n')
		.map((line) => line.trim())
		.find((line) => line.includes('/open#2.'))
	expect(publicLink).toMatch(
		/\/r\/[A-Za-z0-9_-]{22}#2\.[A-Za-z0-9_-]{43}\.[A-Za-z0-9_-]{43}$/,
	)
	expect(privateLink).toBeDefined()

	const big = twoChunks()
	await page.goto(publicLink ?? '')
	await expect(page.getByRole('button', { name: 'Add files' })).toBeVisible({
		timeout: 5000,
	})
	await page.locator('#attach-input').setInputFiles([
		{ name: 'big.bin', mimeType: 'application/octet-stream', buffer: big },
		{ name: 'ñandú 🦭.txt', mimeType: 'text/plain', buffer: Buffer.from('x') },
	])
	await expect(page.locator('.fname', { hasText: 'big.bin' })).toBeVisible()
	await page
		.getByLabel('Secret', { exact: true })
		.fill('two files from a browser')
	await touchTap(page.getByRole('button', { name: 'Send response' }))
	await expect(page.getByRole('heading', { name: 'Sent' })).toBeVisible({
		timeout: 60000,
	})

	const dir = test.info().outputPath('received-response')
	mkdirSync(dir, { mode: 0o700 })
	const { stdout: gotStdout } = run([
		'answer',
		'--output-dir',
		dir,
		privateLink ?? '',
	])
	expect(gotStdout).toBe('')
	expect(readdirSync(dir).sort()).toEqual([
		'big.bin',
		'note.txt',
		'ñandú 🦭.txt',
	])
	expect(readFileSync(join(dir, 'big.bin')).equals(big)).toBe(true)
	expect(readFileSync(join(dir, 'ñandú 🦭.txt'), 'utf8')).toBe('x')
	expect(readFileSync(join(dir, 'note.txt'), 'utf8')).toBe(
		'two files from a browser',
	)
})
