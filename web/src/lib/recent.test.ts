/**
 * The recent list is the only thing this app writes to storage, and it holds
 * a capability: these tests pin what may be stored (the manage link and its
 * dates, nothing else), that expired rows are dropped, and that a browser
 * which refuses storage breaks nothing.
 */

import * as fc from 'fast-check'
import { afterEach, describe, expect, it, vi } from 'vite-plus/test'
import {
	entryFromCreated,
	forget,
	forgetAll,
	LIMIT,
	listRecent,
	manageTarget,
	type RecentEntry,
	remember,
	restoreRecent,
	STORAGE_KEY,
} from './recent'

/** fakeStorage is a localStorage that lives in a Map and can be inspected. */
function fakeStorage(): Storage & { dump: () => string } {
	const map = new Map<string, string>()
	return {
		get length() {
			return map.size
		},
		clear: () => map.clear(),
		getItem: (key) => map.get(key) ?? null,
		key: (index) => [...map.keys()][index] ?? null,
		removeItem: (key) => {
			map.delete(key)
		},
		setItem: (key, value) => {
			map.set(key, value)
		},
		dump: () => [...map.values()].join('\n'),
	}
}

/** id makes a valid 22-character secret id. */
const id = (n: number): string => n.toString(36).padStart(22, '0')

/** token makes a valid 43-character manage token. */
const token = (n: number): string => n.toString(36).padStart(43, 'b')

/** manageLink builds the only URL shape the module accepts. */
const manageLink = (n: number): string =>
	`https://sealbox.example/s/${id(n)}/manage#1.${token(n)}`

/** row builds a stored entry that expires at `expires`. */
function row(
	n: number,
	{ created = Date.UTC(2026, 0, 1), expires = Date.UTC(2027, 0, 1) } = {},
): RecentEntry {
	return {
		created_at: new Date(created).toISOString(),
		expires_at: new Date(expires).toISOString(),
		views: 1,
		manage_link: manageLink(n),
	}
}

afterEach(() => {
	vi.unstubAllGlobals()
})

describe('recent links', () => {
	it('builds a row with the manage link and nothing else', () => {
		const entry = entryFromCreated(
			{
				expiresAt: new Date(Date.UTC(2027, 0, 1)),
				views: 3,
				manageLink: manageLink(7),
			},
			new Date(Date.UTC(2026, 0, 1)),
		)
		expect(Object.keys(entry).sort()).toEqual([
			'created_at',
			'expires_at',
			'manage_link',
			'views',
		])
		expect(entry).toEqual({
			...row(7, { created: Date.UTC(2026, 0, 1) }),
			views: 3,
		})
		expect(entry.views).toBe(3)
	})

	it('never stores the share link or the key', () => {
		const storage = fakeStorage()
		vi.stubGlobal('localStorage', storage)
		const secretId = id(9)
		const key = 'Z'.repeat(43)
		const created = {
			expiresAt: new Date(Date.UTC(2027, 0, 1)),
			views: 1,
			manageLink: `https://sealbox.example/s/${secretId}/manage#1.${token(9)}`,
			// The two fields the created page also holds: neither may be stored.
			link: `https://sealbox.example/s/${secretId}#1.${key}`,
			linkNoKey: `https://sealbox.example/s/${secretId}`,
			key,
		}
		remember(entryFromCreated(created))

		const dumped = storage.dump()
		expect(dumped).not.toContain(key)
		expect(dumped).not.toContain(`${secretId}#`)
		expect(dumped).toContain(`${secretId}/manage#1.`)
		// Only the four documented fields reach storage.
		const stored = JSON.parse(dumped) as Record<string, unknown>[]
		expect(Object.keys(stored[0] ?? {}).sort()).toEqual([
			'created_at',
			'expires_at',
			'manage_link',
			'views',
		])
	})

	it('drops expired rows and forgets them in storage too', () => {
		const storage = fakeStorage()
		vi.stubGlobal('localStorage', storage)
		const now = Date.UTC(2026, 5, 1)
		remember(
			row(1, { expires: Date.UTC(2026, 4, 1) }), // expired yesterday
		)
		remember(row(2, { expires: Date.UTC(2026, 6, 1) })) // still alive

		const listed = listRecent(now)
		expect(listed.map((e) => e.manage_link)).toEqual([manageLink(2)])
		const stored = JSON.parse(storage.dump()) as RecentEntry[]
		expect(stored.map((e) => e.manage_link)).toEqual([manageLink(2)])
	})

	it('lists the newest first, once per link', () => {
		const storage = fakeStorage()
		vi.stubGlobal('localStorage', storage)
		const now = Date.UTC(2026, 5, 1)
		const older = row(1, { created: Date.UTC(2026, 3, 1) })
		const newer = row(2, { created: Date.UTC(2026, 4, 1) })
		remember(older)
		remember(newer)
		// A second write of the same link replaces the row.
		remember({ ...older, views: 9 })

		const listed = listRecent(now)
		expect(listed.map((e) => e.manage_link)).toEqual([
			newer.manage_link,
			older.manage_link,
		])
		expect(listed.find((e) => e.manage_link === older.manage_link)?.views).toBe(
			9,
		)
	})

	it('caps the list and keeps the newest rows', () => {
		const storage = fakeStorage()
		vi.stubGlobal('localStorage', storage)
		const now = Date.UTC(2026, 5, 1)
		for (let n = 0; n < LIMIT + 5; n++) {
			remember(row(n, { created: Date.UTC(2026, 0, 2) + n * 1000 }))
		}
		const listed = listRecent(now)
		expect(listed).toHaveLength(LIMIT)
		expect(listed[0]?.manage_link).toBe(manageLink(LIMIT + 4))
		expect(storage.dump().length).toBeGreaterThan(0)
	})

	it('rejects a link that is not a manage link of this origin', () => {
		// W6: a row already in localStorage must never reach an href with a
		// scheme or another origin, however it got there.
		vi.stubGlobal('location', { origin: 'https://sealbox.example' })
		const storage = fakeStorage()
		vi.stubGlobal('localStorage', storage)
		storage.setItem(
			STORAGE_KEY,
			JSON.stringify([
				{
					...row(1),
					manage_link: `javascript:alert(1)//s/${id(1)}/manage#1.${token(1)}`,
				},
				{
					...row(2),
					manage_link: `https://evil.example/s/${id(2)}/manage#1.${token(2)}`,
				},
				{
					...row(3),
					manage_link: `/s/${id(3)}/manage#1.${token(3)}`,
				},
				row(4),
			]),
		)
		const kept = listRecent(Date.UTC(2026, 5, 1)).map((e) => e.manage_link)
		expect(kept).toHaveLength(2)
		expect(kept).toContain(manageLink(4))
		expect(kept).toContain(`/s/${id(3)}/manage#1.${token(3)}`)
	})

	it('ignores anything that is not a row this app wrote', () => {
		const storage = fakeStorage()
		vi.stubGlobal('localStorage', storage)
		storage.setItem(STORAGE_KEY, '{not json')
		expect(listRecent()).toEqual([])

		storage.setItem(
			STORAGE_KEY,
			JSON.stringify([
				{ ...row(1), manage_link: 'https://evil.example/#1.key' },
				{ ...row(2), views: 'many' },
				{ ...row(3), created_at: 'yesterday' },
				null,
				'row',
				row(4, { expires: Date.UTC(2026, 6, 1) }),
			]),
		)
		expect(listRecent(Date.UTC(2026, 5, 1)).map((e) => e.manage_link)).toEqual([
			manageLink(4),
		])
	})

	it('drops every row with the wrong expiry, for any generated list', async () => {
		await fc.assert(
			fc.property(
				fc.array(
					fc.record({
						id: fc.integer({ min: 1, max: 1000 }),
						created: fc.integer({ min: 0, max: 10_000 }),
						expires: fc.integer({ min: 0, max: 10_000 }),
					}),
					{ maxLength: 40 },
				),
				fc.integer({ min: 0, max: 10_000 }),
				(rows, now) => {
					const storage = fakeStorage()
					vi.stubGlobal('localStorage', storage)
					for (const r of rows) {
						remember(
							row(r.id, {
								created: Date.UTC(2026, 0, 1) + r.created * 1000,
								expires: Date.UTC(2026, 0, 1) + r.expires * 1000,
							}),
						)
					}
					const listed = listRecent(Date.UTC(2026, 0, 1) + now * 1000)
					// Every row that shows still expires in the future, no link
					// appears twice, and the list never exceeds the cap.
					expect(
						listed.every(
							(e) =>
								Date.parse(e.expires_at) > Date.UTC(2026, 0, 1) + now * 1000,
						),
					).toBe(true)
					expect(new Set(listed.map((e) => e.manage_link)).size).toBe(
						listed.length,
					)
					expect(listed.length).toBeLessThanOrEqual(LIMIT)
				},
			),
		)
	})

	it('removes one row and then all of them', () => {
		const storage = fakeStorage()
		vi.stubGlobal('localStorage', storage)
		const now = Date.UTC(2026, 5, 1)
		remember(row(1, { created: Date.UTC(2026, 4, 1) }))
		remember(row(2, { created: Date.UTC(2026, 4, 2) }))

		forget(manageLink(1))
		expect(listRecent(now).map((e) => e.manage_link)).toEqual([manageLink(2)])

		// The last row going leaves no empty list behind in a shared profile.
		forget(manageLink(2))
		expect(storage.getItem(STORAGE_KEY)).toBeNull()

		remember(row(1, { created: Date.UTC(2026, 4, 1) }))
		forgetAll()
		expect(storage.getItem(STORAGE_KEY)).toBeNull()
		expect(listRecent(now)).toEqual([])
	})

	it('restores removed rows in their order with the current storage', () => {
		vi.stubGlobal('location', { origin: 'https://sealbox.example' })
		const storage = fakeStorage()
		vi.stubGlobal('localStorage', storage)
		const now = Date.UTC(2026, 5, 1)
		const first = row(1, { created: Date.UTC(2026, 4, 1) })
		const second = row(2, { created: Date.UTC(2026, 4, 2) })
		const third = row(3, { created: Date.UTC(2026, 4, 3) })
		// Another tab added a newer row before Undo was pressed.
		remember(third)

		const restored = restoreRecent([second, first], now)
		expect(restored.map((e) => e.manage_link)).toEqual([
			third.manage_link,
			second.manage_link,
			first.manage_link,
		])
		const stored = JSON.parse(storage.dump()) as RecentEntry[]
		expect(stored.map((e) => e.manage_link)).toEqual([
			third.manage_link,
			second.manage_link,
			first.manage_link,
		])
	})

	it('merges without duplicates and keeps the existing row', () => {
		vi.stubGlobal('location', { origin: 'https://sealbox.example' })
		const storage = fakeStorage()
		vi.stubGlobal('localStorage', storage)
		const now = Date.UTC(2026, 5, 1)
		const already = { ...row(2, { created: Date.UTC(2026, 4, 2) }), views: 9 }
		remember(already)
		const restored = restoreRecent(
			[
				{ ...row(2, { created: Date.UTC(2026, 4, 2) }), views: 1 },
				row(1, { created: Date.UTC(2026, 4, 1) }),
			],
			now,
		)
		expect(restored).toHaveLength(2)
		expect(restored[0]?.views).toBe(9)
		expect(restored.map((e) => e.manage_link)).toEqual([
			already.manage_link,
			manageLink(1),
		])
	})

	it('restoring keeps the limit and drops expired or invalid rows', () => {
		vi.stubGlobal('location', { origin: 'https://sealbox.example' })
		const storage = fakeStorage()
		vi.stubGlobal('localStorage', storage)
		const now = Date.UTC(2026, 5, 1)
		const removed: RecentEntry[] = [
			row(999, {
				created: Date.UTC(2026, 4, 30),
				expires: Date.UTC(2026, 4, 31),
			}),
			{
				...row(998, { created: Date.UTC(2026, 4, 29) }),
				manage_link: `javascript:alert(1)//s/${id(998)}/manage#1.${token(998)}`,
			},
			{
				...row(997, { created: Date.UTC(2026, 4, 29) }),
				manage_link: `https://evil.example/s/${id(997)}/manage#1.${token(997)}`,
			},
			...Array.from({ length: LIMIT + 3 }, (_, n) =>
				row(n, { created: Date.UTC(2026, 0, 2) + n * 1000 }),
			),
		]
		const restored = restoreRecent(removed, now)
		expect(restored).toHaveLength(LIMIT)
		const links = restored.map((e) => e.manage_link)
		expect(links).not.toContain(manageLink(999))
		expect(links).not.toContain(removed[1]?.manage_link)
		expect(links).not.toContain(removed[2]?.manage_link)
		expect(links[0]).toBe(manageLink(LIMIT + 2))
	})

	it('reads a stored link back as an id and a token', () => {
		expect(manageTarget(row(5))).toEqual({ id: id(5), token: token(5) })
		expect(
			manageTarget({ ...row(5), manage_link: 'https://sealbox.example/s/x' }),
		).toBeNull()
	})

	it('does nothing when the browser refuses storage', () => {
		const blocked = Object.getOwnPropertyDescriptor(globalThis, 'localStorage')
		Object.defineProperty(globalThis, 'localStorage', {
			configurable: true,
			get() {
				throw new Error('storage is blocked')
			},
		})
		try {
			expect(listRecent()).toEqual([])
			expect(() => remember(row(1))).not.toThrow()
			expect(() => forget(manageLink(1))).not.toThrow()
			expect(() => forgetAll()).not.toThrow()
		} finally {
			if (blocked) Object.defineProperty(globalThis, 'localStorage', blocked)
			else Reflect.deleteProperty(globalThis, 'localStorage')
		}
	})

	it('survives a storage that throws on read and write', () => {
		vi.stubGlobal('localStorage', {
			getItem() {
				throw new Error('denied')
			},
			setItem() {
				throw new Error('full')
			},
			removeItem() {
				throw new Error('denied')
			},
		})
		expect(listRecent()).toEqual([])
		expect(() => remember(row(1))).not.toThrow()
	})
})
