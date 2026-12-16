// Save logic for decrypted files (spec §3.6 "Where decrypted files go").
//
// The client picks a sink before it spends a view, from the padded sizes in
// the public metadata. The download is offered only after the last chunk
// verifies, so bytes handed to the browser's download manager can never be
// withdrawn unverified.

import { blobSize } from './crypto/stream'
import { NotFound } from './sealbox'

/** In-memory budget: total padded size up to this goes to a Blob (spec §3.6). */
export const IN_MEMORY_BUDGET = 64 * 1024 * 1024 // 64 MiB

/** DOWNLOAD_WINDOW_MS is how long a read's file grants live (spec §6.1). */
export const DOWNLOAD_WINDOW_MS = 10 * 60 * 1000

/** downloadDeadline is the end of a read's download window: ten minutes from
 * the reveal, or the record expiry when that comes first (spec §6.1). */
export function downloadDeadline(now: Date, expiresAt: Date | null): Date {
	const cap = new Date(now.getTime() + DOWNLOAD_WINDOW_MS)
	return expiresAt !== null && expiresAt.getTime() < cap.getTime()
		? expiresAt
		: cap
}

/** SaveOutcome tells a saved file from a failed decrypt and a grant that has
 * already expired (the uniform 404 after the download window). */
export type SaveOutcome = 'saved' | 'failed' | 'expired'

/** Sink the client picked for this download (spec §3.6). */
export type Sink = 'blob' | 'file-system' | 'none'

/**
 * pickSink chooses where the decrypted file goes.
 *
 * - totalPadded <= in-memory budget: a Blob works everywhere.
 * - larger, File System Access API available: stream to disk chunk by chunk.
 * - larger, no API: refuse before spending a view.
 */
export function pickSink(
	totalPadded: number,
	inMemoryBudget: number,
	hasFileSystemAccess: boolean,
): Sink {
	if (totalPadded <= inMemoryBudget) return 'blob'
	return hasFileSystemAccess ? 'file-system' : 'none'
}

/**
 * canReveal reports whether the client may even call `read` for files of
 * this total padded size: 'none' means refusing before spending a view
 * (spec §3.6).
 */
export function canReveal(
	totalPadded: number,
	inMemoryBudget: number,
	hasFileSystemAccess: boolean,
): boolean {
	return pickSink(totalPadded, inMemoryBudget, hasFileSystemAccess) !== 'none'
}

/**
 * saveBlob triggers a browser download of a Blob with the given file name.
 * The Blob URL is revoked after the click so it does not leak (spec §3.6:
 * "Revoke Blob URLs after use").
 */
export function saveBlob(blob: Blob, fileName: string): void {
	const url = URL.createObjectURL(blob)
	const a = document.createElement('a')
	a.href = url
	a.download = fileName
	document.body.appendChild(a)
	a.click()
	a.remove()
	// Give the download manager a tick to pick up the URL, then revoke.
	setTimeout(() => URL.revokeObjectURL(url), 1000)
}

/**
 * pickSaveFile opens the File System Access save picker. Call it straight
 * from the click handler, before any await: browsers only open the picker
 * while the click's user activation is still fresh. Returns null when the
 * API is missing or the user cancelled.
 */
export async function pickSaveFile(
	fileName: string,
): Promise<FileSystemFileHandle | null> {
	const win = window as unknown as {
		showSaveFilePicker?: (opts: {
			suggestedName: string
		}) => Promise<FileSystemFileHandle>
	}
	if (!win.showSaveFilePicker) return null
	try {
		return await win.showSaveFilePicker({ suggestedName: fileName })
	} catch {
		// User cancelled the picker: not a failure, just no file.
		return null
	}
}

/**
 * writeToFile writes the decrypted stream to a picked file chunk by chunk.
 * Returns true only after the last chunk verified and the file closed.
 *
 * On failure the write is aborted, so the file is left empty (spec §3.6:
 * "on failure the file is truncated to zero") and never looks complete.
 */
export async function writeToFile(
	handle: FileSystemFileHandle,
	stream: ReadableStream<Uint8Array>,
): Promise<boolean> {
	const writable = await handle.createWritable({ keepExistingData: false })
	try {
		const reader = stream.getReader()
		for (;;) {
			const { done, value } = await reader.read()
			if (done) break
			await writable.write(value as unknown as FileSystemWriteChunkType)
		}
		await writable.close()
		return true
	} catch {
		try {
			await writable.abort()
		} catch {
			// Abort can fail if the stream already errored; nothing to do.
		}
		return false
	}
}

/**
 * saveDecrypted saves one decrypted file to the sink its size allows
 * (spec §3.6): a Blob up to the in-memory budget, a picked file above it.
 *
 * The sink is picked from the padded blob size, the same number the reveal
 * pages compared against the budget before spending a view, so the two
 * decisions can never disagree over the Padmé cushion.
 *
 * `decrypt` runs only once the sink is known, and the picker opens before it,
 * so a cancelled picker or an unsupported browser spends nothing. Returns true
 * only when the whole plaintext verified and reached the sink.
 */
export async function saveDecryptedDetailed(
	name: string,
	size: number,
	decrypt: () => Promise<AsyncIterable<Uint8Array>>,
): Promise<SaveOutcome> {
	const sink = pickSink(blobSize(size), IN_MEMORY_BUDGET, hasFileSystemAccess())
	let handle: FileSystemFileHandle | null = null
	if (sink === 'file-system') {
		handle = await pickSaveFile(name)
		if (!handle) return 'failed'
	} else if (sink === 'none') {
		return 'failed'
	}
	try {
		const plain = await decrypt()
		const stream = new ReadableStream<Uint8Array>({
			async start(controller) {
				try {
					for await (const chunk of plain) controller.enqueue(chunk)
					controller.close()
				} catch (e) {
					controller.error(e)
				}
			},
		})
		if (handle) return (await writeToFile(handle, stream)) ? 'saved' : 'failed'
		saveBlob(await new Response(stream).blob(), name)
		return 'saved'
	} catch (err) {
		// A 404 after the grant window means the time to download is over;
		// any other failure is a generic decrypt or transport failure.
		return err instanceof NotFound ? 'expired' : 'failed'
	}
}

/** saveDecrypted saves one file and reports only whether it worked. */
export async function saveDecrypted(
	name: string,
	size: number,
	decrypt: () => Promise<AsyncIterable<Uint8Array>>,
): Promise<boolean> {
	return (await saveDecryptedDetailed(name, size, decrypt)) === 'saved'
}

/** reports whether the File System Access API is available. */
export function hasFileSystemAccess(): boolean {
	return typeof window !== 'undefined' && 'showSaveFilePicker' in window
}
