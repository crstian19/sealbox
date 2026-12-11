package store

// Direct tests of the in-memory stored-bytes account (§9
// SEALBOX_MAX_STORED_BYTES). The shared conformance suite checks the same
// rules through both backends; these pin the account's own bookkeeping,
// including the paths the backend calls make awkward to reach twice.

import (
	"testing"
	"time"
)

func TestStoredBytes(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

	t.Run("under, at and over the cap", func(t *testing.T) {
		b := NewStoredBytes(100)
		if !b.take("a", 40, start.Add(time.Hour), start) {
			t.Fatal("under the cap: refused")
		}
		if !b.take("b", 60, start.Add(time.Hour), start) {
			t.Fatal("at the cap: refused")
		}
		if b.take("c", 1, start.Add(time.Hour), start) {
			t.Fatal("over the cap: allowed")
		}
		if got := b.total(); got != 100 {
			t.Fatalf("total = %d, want 100: a refused take counted", got)
		}
	})

	t.Run("a cap of 0 turns the account off", func(t *testing.T) {
		b := NewStoredBytes(0)
		for i := range 10 {
			if !b.take(string(rune('a'+i)), 1<<40, start.Add(time.Hour), start) {
				t.Fatalf("take %d refused with the cap off", i)
			}
		}
		if got := b.total(); got != 0 {
			t.Fatalf("total = %d, want 0 with the cap off", got)
		}
	})

	t.Run("give is idempotent", func(t *testing.T) {
		b := NewStoredBytes(100)
		if !b.take("a", 60, start.Add(time.Hour), start) {
			t.Fatal("take refused")
		}
		b.give("a")
		b.give("a")
		if got := b.total(); got != 0 {
			t.Fatalf("total = %d, want 0 after two gives of the same record", got)
		}
		if !b.take("b", 100, start.Add(time.Hour), start) {
			t.Fatal("the whole cap is free after the double give")
		}
	})

	t.Run("reclaim frees only the due entries", func(t *testing.T) {
		b := NewStoredBytes(100)
		if !b.take("due", 40, start.Add(time.Minute), start) {
			t.Fatal("take refused")
		}
		if !b.take("later", 60, start.Add(time.Hour), start) {
			t.Fatal("take refused")
		}
		b.reclaim(start.Add(2 * time.Minute))
		if got := b.total(); got != 60 {
			t.Fatalf("total = %d, want the 60 of the record still alive", got)
		}
		b.reclaim(start.Add(2 * time.Hour))
		if got := b.total(); got != 0 {
			t.Fatalf("total = %d, want 0 after both deadlines passed", got)
		}
	})

	t.Run("rescore moves the deadline without counting again", func(t *testing.T) {
		b := NewStoredBytes(100)
		// A pending record dies at the pending window; once ready it lives
		// until its expiry.
		if !b.take("a", 40, start.Add(15*time.Minute), start) {
			t.Fatal("take refused")
		}
		if !b.rescore("a", start.Add(24*time.Hour), 40) {
			t.Fatal("rescore of a held record reported it lost")
		}
		b.reclaim(start.Add(time.Hour))
		if got := b.total(); got != 40 {
			t.Fatalf("total = %d, want 40: the rescores deadline was not honoured", got)
		}
		b.reclaim(start.Add(25 * time.Hour))
		if got := b.total(); got != 0 {
			t.Fatalf("total = %d, want 0 after the rescored deadline", got)
		}
	})

	t.Run("a rescore of an entry already at that deadline still reports it held", func(t *testing.T) {
		// The Valkey script checks the entry before it writes, so an entry that
		// already sits at the record's expiry is present, not lost: a retried
		// ready transition must not answer not found.
		b := NewStoredBytes(100)
		if !b.take("a", 40, start.Add(15*time.Minute), start) {
			t.Fatal("take refused")
		}
		if !b.rescore("a", start.Add(24*time.Hour), 40) {
			t.Fatal("first rescore: the account lost the entry")
		}
		if !b.rescore("a", start.Add(24*time.Hour), 40) {
			t.Fatal("second rescore at the same deadline: the entry looked lost")
		}
		if got := b.total(); got != 40 {
			t.Fatalf("total = %d, want 40: the second rescore counted again", got)
		}
	})

	t.Run("the next take reclaims a due entry first", func(t *testing.T) {
		b := NewStoredBytes(100)
		if !b.take("old", 100, start.Add(time.Minute), start) {
			t.Fatal("take refused")
		}
		// The deadline passed and nobody called reclaim: the take itself must
		// see the freed bytes.
		if !b.take("new", 100, start.Add(time.Hour), start.Add(2*time.Minute)) {
			t.Fatal("take after a due entry: refused, the due bytes were not reclaimed")
		}
		if got := b.total(); got != 100 {
			t.Fatalf("total = %d, want 100", got)
		}
	})

	t.Run("a rescore after the bytes were given back counts nothing again", func(t *testing.T) {
		// The Valkey script moves the expiry entry with ZADD XX, so an entry
		// the reclaim already freed is never re-created. The account must
		// behave the same way: a later rescore of a dead record leaves the
		// count alone, so the counter can never go below the live records nor
		// below zero.
		b := NewStoredBytes(100)
		if !b.take("a", 100, start.Add(15*time.Minute), start) {
			t.Fatal("take refused")
		}
		b.reclaim(start.Add(16 * time.Minute))
		if got := b.total(); got != 0 {
			t.Fatalf("total = %d, want 0 after the reclaim", got)
		}
		if b.rescore("a", start.Add(24*time.Hour), 40) {
			t.Fatal("a rescore of a record the account does not hold reported it held")
		}
		b.reclaim(start.Add(25 * time.Hour))
		if got := b.total(); got != 0 {
			t.Fatalf("total = %d, want 0: a rescore of a reclaimed record counted its bytes again", got)
		}
		if !b.take("b", 100, start.Add(48*time.Hour), start.Add(26*time.Hour)) {
			t.Fatal("the whole cap is free: the phantom entry still held bytes")
		}
	})

	t.Run("a reserve whose record never landed is freed at its deadline", func(t *testing.T) {
		// The reserve counts the bytes before the record exists. A crash in
		// between leaves the entry alone, and the deadline gives the bytes
		// back with no record to burn.
		b := NewStoredBytes(100)
		if !b.take("never-written", 100, start.Add(15*time.Minute), start) {
			t.Fatal("take refused")
		}
		if got := b.total(); got != 100 {
			t.Fatalf("total = %d, want the 100 the crash left behind", got)
		}
		b.reclaim(start.Add(15 * time.Minute))
		if got := b.total(); got != 0 {
			t.Fatalf("total = %d, want 0 after the deadline", got)
		}
	})
}
