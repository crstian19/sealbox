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
 * saveWithPicker writes the stream to disk through the File System Access
 * API. Returns true when the file was written, false when the user cancelled
 * or the write failed.
 *
 * The file is truncated to zero on failure (spec §3.6: "on failure the file
 * is truncated to zero"), so a partial file is never left behind as if it
 * were complete. The UI only reports success after the last chunk verifies.
 */
export async function saveWithPicker(
	stream: ReadableStream<Uint8Array>,
	fileName: string,
): Promise<boolean> {
	const win = window as unknown as {
		showSaveFilePicker?: (opts: {
			suggestedName: string
			types?: { description: string; accept: Record<string, string[]> }[]
		}) => Promise<FileSystemFileHandle>
	}
	if (!win.showSaveFilePicker) return false

	let handle: FileSystemFileHandle
	try {
		handle = await win.showSaveFilePicker({ suggestedName: fileName })
	} catch {
		// User cancelled the picker: not a failure, just no file.
		return false
	}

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
		// Truncate to zero so a partial file is never mistaken for complete.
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
