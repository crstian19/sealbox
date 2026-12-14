import * as crypto from 'node:crypto'
import * as fs from 'node:fs'
import { expect, test } from './fixtures.ts'
import { touchTap } from './touch.ts'

/** Create a secret with attached files, then reveal and download in a fresh context. */
test('file attachments: create, reveal, download', async ({
	page,
	context,
}) => {
	await page.goto('/')

	// Wait for limits to load.
	await expect(page.getByRole('button', { name: 'Add files' })).toBeVisible({
		timeout: 5000,
	})

	// Create two small files with known content.
	const file1Content = 'hello from sealbox file one'
	const file2Content = 'second file content for testing'

	// Set files via the hidden input (Playwright can't drag-drop in all contexts).
	const fileInput = page.locator('#attach-input')
	await fileInput.setInputFiles([
		{
			name: 'note1.txt',
			mimeType: 'text/plain',
			buffer: Buffer.from(file1Content),
		},
		{
			name: 'note2.txt',
			mimeType: 'text/plain',
			buffer: Buffer.from(file2Content),
		},
	])

	// Verify both files appear in the list.
	await expect(page.locator('.fname', { hasText: 'note1.txt' })).toBeVisible()
	await expect(page.locator('.fname', { hasText: 'note2.txt' })).toBeVisible()

	// A text message travels with the files in the same payload.
	const message = 'the files are <attached> & ready'
	await page.getByLabel('Secret', { exact: true }).fill(message)
	await touchTap(page.getByRole('button', { name: 'Create link' }))
	await expect(
		page.getByRole('heading', { name: 'Your link is ready' }),
	).toBeVisible({ timeout: 20000 })

	const link = await page.locator('#link').inputValue()
	expect(link).toMatch(/\/s\/[A-Za-z0-9_-]{22}#1\.[A-Za-z0-9_-]{43}$/)

	// Open in a fresh context (simulates the recipient).
	const page2 = await context.newPage()
	await page2.goto(link)

	// The key leaves the address bar.
	await expect(page2).not.toHaveURL(/#/)
	await touchTap(page2.getByRole('button', { name: 'Reveal secret' }))
	await expect(page2.locator('.fname', { hasText: 'note1.txt' })).toBeVisible()
	await expect(page2.locator('.fname', { hasText: 'note2.txt' })).toBeVisible()
	await expect(page2.locator('.secret-box .real')).toHaveText(message)
	await expect(page2.getByRole('heading', { name: 'Your files' })).toBeVisible()
	await expect(page2.locator('.fname', { hasText: 'note1.txt' })).toBeVisible()
	await expect(page2.locator('.fname', { hasText: 'note2.txt' })).toBeVisible()

	// Download the first file.
	const download1 = page2.waitForEvent('download')
	await touchTap(page2.getByRole('button', { name: /Download note1\.txt/ }))
	const dl1 = await download1
	const path1 = await dl1.path()
	const content1 = fs.readFileSync(path1, 'utf-8')
	expect(content1).toBe(file1Content)

	// Download the second file.
	const download2 = page2.waitForEvent('download')
	await touchTap(page2.getByRole('button', { name: /Download note2\.txt/ }))
	const dl2 = await download2
	const path2 = await dl2.path()
	const content2 = fs.readFileSync(path2, 'utf-8')
	expect(content2).toBe(file2Content)
})

test('over-limit file shows an error before uploading', async ({ page }) => {
	await page.goto('/')
	await expect(page.getByRole('button', { name: 'Add files' })).toBeVisible({
		timeout: 5000,
	})

	// The default max_files is 10. Create 11 files to exceed it.
	const files = Array.from({ length: 11 }, (_, i) => ({
		name: `file${i}.txt`,
		mimeType: 'text/plain',
		buffer: Buffer.from(`content ${i}`),
	}))

	const fileInput = page.locator('#attach-input')
	await fileInput.setInputFiles(files)

	// The error message should appear.
	await expect(page.getByRole('alert')).toContainText('Too many files')
	// The create button should be disabled.
	await expect(page.getByRole('button', { name: 'Create link' })).toBeDisabled()
})

test('file-only secret works (no text)', async ({ page, context }) => {
	await page.goto('/')
	await expect(page.getByRole('button', { name: 'Add files' })).toBeVisible({
		timeout: 5000,
	})

	const content = 'file-only secret content'
	await page.locator('#attach-input').setInputFiles([
		{
			name: 'only.txt',
			mimeType: 'text/plain',
			buffer: Buffer.from(content),
		},
	])
	// No text entered — the button should still be enabled.
	await expect(page.getByRole('button', { name: 'Create link' })).toBeEnabled()
	await touchTap(page.getByRole('button', { name: 'Create link' }))
	await expect(
		page.getByRole('heading', { name: 'Your link is ready' }),
	).toBeVisible({ timeout: 15000 })

	const link = await page.locator('#link').inputValue()

	const page2 = await context.newPage()
	await page2.goto(link)
	await touchTap(page2.getByRole('button', { name: 'Reveal secret' }))

	// No text secret shown (the {#if secret} guard hides the <pre>).
	await expect(page2.locator('.secret-box .real')).not.toBeVisible()
	// Files are shown.
	await expect(page2.getByRole('heading', { name: 'Your files' })).toBeVisible()
	await expect(page2.locator('.fname', { hasText: 'only.txt' })).toBeVisible()

	const download = page2.waitForEvent('download')
	await touchTap(page2.getByRole('button', { name: /Download only\.txt/ }))
	const dl = await download
	const path = await dl.path()
	const got = fs.readFileSync(path, 'utf-8')
	expect(got).toBe(content)
})

/** The attach control asks for files with a paperclip key. */
test('the attach control shows a paperclip', async ({ page }) => {
	await page.goto('/')
	await expect(page.getByRole('button', { name: 'Add files' })).toBeVisible()
	const drop = page.getByRole('button', { name: 'Add files' })
	await expect(drop.locator('svg[data-icon="paperclip"]')).toBeVisible()
})

/**
 * A download body arrives in 16–64 KiB values, never one blob (spec §3.6), so
 * a file of several 1 MiB chunks only decrypts if every chunk is read whole.
 * Small text files hid this: they fit in one network value.
 */
test('a multi-chunk file downloads byte for byte', async ({
	page,
	context,
}) => {
	// 2.75 MiB: three chunks at the 1 MiB chunk size, with the last one short.
	test.slow()
	await page.goto('/')
	await expect(page.getByRole('button', { name: 'Add files' })).toBeVisible({
		timeout: 5000,
	})

	const content = crypto.randomBytes(Math.round(2.75 * 1024 * 1024))
	await page.locator('#attach-input').setInputFiles([
		{
			name: 'random.bin',
			mimeType: 'application/octet-stream',
			buffer: content,
		},
	])
	await touchTap(page.getByRole('button', { name: 'Create link' }))
	await expect(
		page.getByRole('heading', { name: 'Your link is ready' }),
	).toBeVisible({ timeout: 30000 })
	const link = await page.locator('#link').inputValue()

	const page2 = await context.newPage()
	await page2.goto(link)
	await touchTap(page2.getByRole('button', { name: 'Reveal secret' }))
	await expect(page2.locator('.fname', { hasText: 'random.bin' })).toBeVisible()

	const download = page2.waitForEvent('download')
	await touchTap(page2.getByRole('button', { name: /Download random\.bin/ }))
	const got = fs.readFileSync(await (await download).path())
	expect(got.length).toBe(content.length)
	expect(got.equals(content)).toBe(true)
})

/**
 * A file name is attacker-chosen text, never markup: the reveal page renders
 * it through `{sanitiseFileName(file.name)}`, so a name that looks like an
 * element must stay a text node and an `onerror` must never run.
 */
test('a file named like markup renders as text', async ({ page, context }) => {
	const hostileName = '<img src=x onerror=alert(1)>.txt'
	let dialogFired = false
	const watch = (p: typeof page) =>
		p.on('dialog', (dialog) => {
			dialogFired = true
			return dialog.dismiss()
		})

	await page.goto('/')
	await expect(page.getByRole('button', { name: 'Add files' })).toBeVisible({
		timeout: 5000,
	})
	watch(page)
	await page.locator('#attach-input').setInputFiles([
		{
			name: hostileName,
			mimeType: 'text/plain',
			buffer: Buffer.from('not markup'),
		},
	])

	// The creator page shows the same name: text, with no element inside.
	await expect(page.locator('.fname')).toHaveText(hostileName)
	await expect(page.locator('.fname')).toHaveJSProperty('childElementCount', 0)

	await page.getByLabel('Secret', { exact: true }).fill('name check')
	await touchTap(page.getByRole('button', { name: 'Create link' }))
	await expect(
		page.getByRole('heading', { name: 'Your link is ready' }),
	).toBeVisible({ timeout: 20000 })
	const link = await page.locator('#link').inputValue()

	// The recipient sees the name in the same way.
	const page2 = await context.newPage()
	watch(page2)
	await page2.goto(link)
	await expect(page2).not.toHaveURL(/#/)
	await touchTap(page2.getByRole('button', { name: 'Reveal secret' }))
	await expect(page2.locator('.fname')).toHaveText(hostileName)
	await expect(page2.locator('.fname')).toHaveJSProperty('childElementCount', 0)
	// No img element in the file list, and no dialog from an onerror handler.
	await expect(page2.locator('.filelist img')).toHaveCount(0)
	expect(dialogFired).toBe(false)
})
