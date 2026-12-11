package store

import (
	"container/heap"
	"sync"
	"time"
)

// StoredBytes is the instance-wide account of declared padded bytes
// (SEALBOX_MAX_STORED_BYTES, spec §9). The in-memory secret store and the
// in-memory request store of one instance share one account, so a cap refuses
// a reservation in either flow, exactly like the global key the Valkey
// backend keeps. A cap of 0 means no cap, like the other byte limits.
//
// Every entry carries the moment its record dies, so the account frees the
// bytes of a record that expired while no operation touched it: the next
// reservation reclaims every due entry before it decides whether it fits, the
// same way the Valkey script reclaims its expiry index. The stores also free
// eagerly on burn, last read, lapse and their own expiry sweep, and every
// free is idempotent, so a record's bytes are subtracted once and only once.
type StoredBytes struct {
	mu       sync.Mutex
	limit    uint64
	used     uint64
	byRecord map[string]storedEntry
	due      expHeap
}

// storedEntry is what one live record holds and when it dies.
type storedEntry struct {
	amount   uint64
	deadline time.Time
}

// NewStoredBytes returns an empty account with the given cap in bytes. A cap
// of 0 turns the account off: every reservation fits and nothing is counted.
func NewStoredBytes(limit uint64) *StoredBytes {
	return &StoredBytes{limit: limit, byRecord: make(map[string]storedEntry)}
}

// take adds amount for record when the account stays at or under the cap, and
// reports whether it did. It reclaims every entry whose deadline passed
// first, so expired bytes never make a reservation wait for a sweep. A
// refused take changes nothing: nothing is counted, which is what the caller
// refuses the reservation on.
func (b *StoredBytes) take(record string, amount uint64, deadline, now time.Time) bool {
	if b.limit == 0 {
		return true
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.reclaimLocked(now)
	if amount == 0 {
		return true
	}
	if b.limit > 0 && b.used+amount > b.limit {
		return false
	}
	b.used += amount
	b.byRecord[record] = storedEntry{amount: amount, deadline: deadline}
	heap.Push(&b.due, expEntry{deadline: deadline, kind: expStored, key: record})
	return true
}

// rescore moves the deadline of a record whose bytes stay counted, and reports
// whether the account still held it. A record counts from the moment it is
// reserved (its pending deadline) until it dies; a secret that becomes ready
// lives until its expiry instead, which is later than the pending window. An
// entry the reclaim already freed is neither added back nor moved: the caller
// answers not found instead of growing the record's life.
func (b *StoredBytes) rescore(record string, deadline time.Time, amount uint64) bool {
	if b.limit == 0 || amount == 0 {
		// The account is off, or the record counts no bytes: nothing is
		// counted, so there is nothing to move and the transition loses
		// nothing.
		return true
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	entry, ok := b.byRecord[record]
	if !ok {
		return false
	}
	if !entry.deadline.Equal(deadline) {
		entry.deadline = deadline
		b.byRecord[record] = entry
		heap.Push(&b.due, expEntry{deadline: deadline, kind: expStored, key: record})
	}
	return true
}

// give returns the bytes a record holds. It is idempotent: a record that was
// already reclaimed or given back subtracts nothing, so the paths that free
// the same record twice (an expiry sweep racing a burn, a lapse racing the
// janitor) cannot drive the count below what was added.
func (b *StoredBytes) give(record string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	entry, ok := b.byRecord[record]
	if !ok {
		return
	}
	b.used -= entry.amount
	delete(b.byRecord, record)
}

// reclaim frees every entry whose deadline passed.
func (b *StoredBytes) reclaim(now time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.reclaimLocked(now)
}

// reclaimLocked pops the due entries. A stale entry (the record moved its
// deadline, or was freed early) is skipped: the map holds the truth.
func (b *StoredBytes) reclaimLocked(now time.Time) {
	for b.due.Len() > 0 && !b.due[0].deadline.After(now) {
		e := heap.Pop(&b.due).(expEntry)
		entry, ok := b.byRecord[e.key]
		if !ok || entry.deadline.After(now) {
			continue
		}
		b.used -= entry.amount
		delete(b.byRecord, e.key)
	}
}

// total reports the bytes the account holds. Tests use it to pin that every
// path gives back exactly what it added.
func (b *StoredBytes) total() uint64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.used
}
