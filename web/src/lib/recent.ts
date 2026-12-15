// Recent links on this device (opt-in).
//
// After creating a secret the reader can keep its *manage* link in this
// browser, so the status of a link sent yesterday is one click away. Only the
// manage link is stored, never the share link and never the key: this list can
// report and delete a secret, it can never open one.
//
// localStorage is shared by everyone who uses the browser profile, which is
// exactly what the /recent page says out loud.

/** STORAGE_KEY holds the list. One key, one JSON array. */
export const STORAGE_KEY = 'sealbox.recent'

/** LIMIT caps the list: it keeps a phone screen honest and every entry costs
 * one status call when /recent opens. Oldest entries fall off the end. */
export const LIMIT = 20

/** One stored row, exactly what the list needs to show and to call the API. */
export interface RecentEntry {
	/** ISO timestamp of the creation. */
	created_at: string
	/** ISO timestamp of the expiry, used to prune the list. */
	expires_at: string
	/** Views the secret was created with (the live count comes from status). */
	views: number
	/** The manage link, key fragment included: the only capability stored. */
	manage_link: string
}

/** MANAGE_LINK is the shape of the path and fragment of a manage link (§3.7). */
const MANAGE_LINK = /\/s\/([A-Za-z0-9_-]{22})\/manage#1\.([A-Za-z0-9_-]{43})$/

/**
 * linkOk accepts only a manage link of this instance: the shape above on an
 * http(s) URL of the current origin, or the same path relative to it. A row
 * that reached localStorage some other way — a shared profile, a script —
 * can never carry another scheme (javascript:, data:, …) or another origin
 * into an href.
 */
function linkOk(link: string): boolean {
	if (!MANAGE_LINK.test(link)) return false
	let url: URL
	try {
		url = new URL(link, globalThis.location?.origin)
	} catch {
		return false
	}
	if (url.protocol !== 'http:' && url.protocol !== 'https:') return false
	// Where the origin is known (a browser), require this instance's own.
	const origin = globalThis.location?.origin
	if (typeof origin === 'string' && url.origin !== origin) return false
	return true
}

/** storage returns localStorage, or null where the browser blocks it. */
function storage(): Storage | null {
	try {
		return globalThis.localStorage ?? null
	} catch {
		return null
	}
}

/** ms parses an ISO timestamp, or returns NaN. */
function ms(value: unknown): number {
	return typeof value === 'string' ? Date.parse(value) : Number.NaN
}

/** isEntry accepts one stored row: the fields, their types and the link. */
function isEntry(value: unknown): value is RecentEntry {
	if (typeof value !== 'object' || value === null) return false
	const row = value as Record<string, unknown>
	return (
		typeof row.manage_link === 'string' &&
		linkOk(row.manage_link) &&
		typeof row.views === 'number' &&
		Number.isFinite(row.views) &&
		row.views >= 0 &&
		!Number.isNaN(ms(row.created_at)) &&
		!Number.isNaN(ms(row.expires_at))
	)
}

/** read parses the stored list; anything unreadable is no list at all. */
function read(): RecentEntry[] {
	const s = storage()
	if (!s) return []
	try {
		const parsed: unknown = JSON.parse(s.getItem(STORAGE_KEY) ?? '[]')
		return Array.isArray(parsed) ? parsed.filter(isEntry) : []
	} catch {
		return []
	}
}

/** write stores the list, newest LIMIT rows, and clears the key when nothing
 * is left: an empty list should not linger in a shared profile. */
function write(entries: RecentEntry[]): void {
	const s = storage()
	if (!s) return
	const kept = entries.slice(0, LIMIT)
	try {
		if (kept.length === 0) s.removeItem(STORAGE_KEY)
		else s.setItem(STORAGE_KEY, JSON.stringify(kept))
	} catch {
		// A full or blocked storage only means the list is not kept.
	}
}

/**
 * listRecent returns the stored rows that are still worth showing: parseable,
 * unexpired, newest first, one row per secret, at most LIMIT. Expired rows are
 * dropped from storage too, so they never come back.
 */
export function listRecent(now: number = Date.now()): RecentEntry[] {
	const stored = read()
	const live: RecentEntry[] = []
	const seen = new Set<string>()
	for (const entry of stored) {
		if (ms(entry.expires_at) <= now) continue
		if (seen.has(entry.manage_link)) continue
		seen.add(entry.manage_link)
		live.push(entry)
	}
	live.sort((a, b) => ms(b.created_at) - ms(a.created_at))
	const kept = live.slice(0, LIMIT)
	if (JSON.stringify(kept) !== JSON.stringify(stored)) write(kept)
	return kept
}

/**
 * remember stores one secret's manage link. A second write of the same link
 * (or a re-creation of the same secret) replaces the row instead of listing it
 * twice. Rows are pruned when the list is read, so a row written here that is
 * already expired simply never shows up.
 */
export function remember(entry: RecentEntry): void {
	if (!isEntry(entry)) return
	const rest = read().filter((row) => row.manage_link !== entry.manage_link)
	write([entry, ...rest])
}

/**
 * restoreRecent merges rows removed from this page back into the stored list.
 * Another tab may have changed storage in the meantime: a row already there
 * wins, duplicates are skipped, and the same link, expiry and limit checks as
 * listRecent apply before anything is written. It returns the restored list.
 */
export function restoreRecent(
	removed: readonly RecentEntry[],
	now: number = Date.now(),
): RecentEntry[] {
	const current = listRecent(now)
	const seen = new Set(current.map((row) => row.manage_link))
	const merged = [...current]
	for (const entry of removed) {
		if (!isEntry(entry)) continue
		if (ms(entry.expires_at) <= now) continue
		if (seen.has(entry.manage_link)) continue
		seen.add(entry.manage_link)
		merged.push(entry)
	}
	merged.sort((a, b) => ms(b.created_at) - ms(a.created_at))
	const kept = merged.slice(0, LIMIT)
	write(kept)
	return kept
}

/** forget drops one row, matched by its manage link. */
export function forget(manageLink: string): void {
	write(read().filter((row) => row.manage_link !== manageLink))
}

/** forgetAll empties the list. */
export function forgetAll(): void {
	const s = storage()
	if (!s) return
	try {
		s.removeItem(STORAGE_KEY)
	} catch {
		// Nothing to do: the list is already unreachable.
	}
}

/** entryFromCreated builds the row a finished creation can be remembered as.
 * It reads only the fields the list needs, so the share link and the key
 * cannot end up in storage by accident. */
export function entryFromCreated(
	created: { expiresAt: Date; views: number; manageLink: string },
	now: Date = new Date(),
): RecentEntry {
	return {
		created_at: now.toISOString(),
		expires_at: created.expiresAt.toISOString(),
		views: created.views,
		manage_link: created.manageLink,
	}
}

/** manageTarget splits a stored link into the id and the token the status call
 * needs, or returns null when the row does not carry both. */
export function manageTarget(
	entry: RecentEntry,
): { id: string; token: string } | null {
	const match = MANAGE_LINK.exec(entry.manage_link)
	const id = match?.[1]
	const token = match?.[2]
	return id && token ? { id, token } : null
}
