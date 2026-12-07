// Save logic for decrypted files (spec §3.6 "Where decrypted files go").
//
// The client picks a sink before it spends a view, from the padded sizes in
// the public metadata. The download is offered only after the last chunk
// verifies, so bytes handed to the browser's download manager can never be
// withdrawn unverified.

/** In-memory budget: total padded size up to this goes to a Blob (spec §3.6). */
export const IN_MEMORY_BUDGET = 64 * 1024 * 1024 // 64 MiB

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

/** reports whether the File System Access API is available. */
export function hasFileSystemAccess(): boolean {
	return typeof window !== 'undefined' && 'showSaveFilePicker' in window
}
