package store

import (
	"crypto/sha256"
	"time"
)

// expKind names what an entry of the expiry heap points at. Both in-memory
// backends share the heap; each one pushes only the kinds it owns and handles
// them in its own expireDue.
type expKind uint8

const (
	expRecord expKind = iota
	expReceipt
	expTombstone
	expGrant
	// expStored belongs to the StoredBytes account, not to a store: its key
	// is the record whose declared bytes the account holds.
	expStored
)

// expEntry is one heap element: the deadline a record, receipt, tombstone or
// grant expires at, the kind that names it and the key (and grant hash) that
// find it in the backend's maps.
type expEntry struct {
	deadline time.Time
	kind     expKind
	key      string
	// hash is the grant hash for expGrant entries; empty otherwise.
	hash [sha256.Size]byte
}

// expHeap is a min-heap of expEntry, ordered by deadline: expireDue pops only
// the entries whose deadline passed, so expiry costs O(log n + due) per call.
// A record's deadline moves when it is completed, so the heap can hold stale
// entries for the same key; expireDue skips those.
type expHeap []expEntry

func (h expHeap) Len() int           { return len(h) }
func (h expHeap) Less(i, j int) bool { return h[i].deadline.Before(h[j].deadline) }
func (h expHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *expHeap) Push(x any)        { *h = append(*h, x.(expEntry)) }
func (h *expHeap) Pop() any {
	old := *h
	n := len(old)
	e := old[n-1]
	*h = old[:n-1]
	return e
}
