package store

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"sync"
	"testing"
	"time"
)

// TestSweep tests that sweepLocked clears expired entries from all maps.
// It exercises the sweep that runs at the start of every public method.
func TestSweep(t *testing.T) {
	t.Parallel()

	clk := &fakeClockSweep{now: time.Unix(0, 0)}
	ms := NewMemory(clk)
	ctx := context.Background()

	// makeReady reserves a record with one declared file, completes it and
	// marks the file uploaded so the record becomes ready.
	makeReady := func() (ID, []byte) {
		fileID := []byte("file")
		fileID = append(fileID, make([]byte, IDSize-len(fileID))...)
		res, err := ms.Reserve(ctx, Reservation{
			Views:  1,
			Expiry: time.Hour,
			Files:  []DeclaredFile{{FileID: fileID, PaddedSize: 256}},
		})
		if err != nil {
			t.Fatalf("reserve: %v", err)
		}
		if err := ms.Complete(ctx, res.ID, res.CreatorToken, Completion{
			LookupHash: sha256Byte([]byte("lookup")),
			ReadHash:   sha256Byte([]byte("read")),
			Envelope:   []byte{0x01},
		}); err != nil {
			t.Fatalf("complete: %v", err)
		}
		if err := ms.MarkFileUploaded(ctx, res.ID, res.CreatorToken, fileID); err != nil {
			t.Fatalf("mark: %v", err)
		}
		return res.ID, res.ManageToken
	}

	// Create 100 records.
	ids := make([]ID, 100)
	tokens := make([][]byte, 100)
	for i := range 100 {
		ids[i], tokens[i] = makeReady()
	}

	// Verify all maps are populated.
	ms.check(t, "pre-read", 100, 100, 0, 0)

	// Read them all (last view: deletes record, creates tombstone, keeps receipt).
	for i := range 100 {
		_, err := ms.Read(ctx, ids[i], []byte("read"))
		if err != nil {
			t.Fatalf("read %d: %v", i, err)
		}
	}

	// After last read: record deleted, tombstone created, receipt kept.
	ms.check(t, "after-read", 0, 100, 100, 200)

	// Burn all (deletes tombstones and grants, receipts kept for original expiry).
	for i := range 100 {
		if err := ms.Burn(ctx, ids[i], tokens[i]); err != nil {
			t.Fatalf("burn %d: %v", i, err)
		}
	}

	// After burn: grants removed, receipts kept for expiry.
	ms.check(t, "after-burn", 0, 100, 0, 0)

	// Advance past all original expiries — receipts should sweep away.
	clk.advance(time.Hour + time.Second)

	// Call any public method to trigger sweep.
	_, _ = ms.Meta(ctx, ids[0], []byte("lookup"))

	// All maps should be empty.
	ms.check(t, "after-sweep", 0, 0, 0, 0)

	// Concurrent sweep test: 50 goroutines each call Meta, should be safe.
	var wg sync.WaitGroup
	for range 50 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = ms.Meta(ctx, ids[0], []byte("lookup"))
		}()
	}
	wg.Wait()

	// Should still sweep correctly.
	ms.check(t, "post-concurrent", 0, 0, 0, 0)
}

// sha256Byte returns the SHA-256 hash of b.
func sha256Byte(b []byte) []byte {
	h := sha256.Sum256(b)
	return h[:]
}

// check asserts the internal map sizes are as expected:
// ids, receipts, tombstones, grants.
func (s *MemStore) check(t *testing.T, phase string, ids, receipts, tombstones, grants int) {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if got := len(s.ids); got != ids {
		t.Errorf("%s: len(ids) = %d, want %d", phase, got, ids)
	}
	if got := len(s.receipts); got != receipts {
		t.Errorf("%s: len(receipts) = %d, want %d", phase, got, receipts)
	}
	if got := len(s.tombstones); got != tombstones {
		t.Errorf("%s: len(tombstones) = %d, want %d", phase, got, tombstones)
	}
	if got := len(s.grants); got != grants {
		t.Errorf("%s: len(grants) = %d, want %d", phase, got, grants)
	}
}

// fakeClockSweep is a clock with an advance method for tests.
type fakeClockSweep struct {
	now time.Time
}

func (c *fakeClockSweep) Now() time.Time { return c.now }
func (c *fakeClockSweep) advance(d time.Duration) {
	c.now = c.now.Add(d)
}

// TestGrantIndex tests the per-secret grant index (sb:{<id>}:gi mirror):
// reads populate it, burn deletes through it, sweep removes empty entries.
func TestGrantIndex(t *testing.T) {
	t.Parallel()

	clk := &fakeClockSweep{now: time.Unix(0, 0)}
	ms := NewMemory(clk)
	ctx := context.Background()

	fileID := []byte("file")
	fileID = append(fileID, make([]byte, IDSize-len(fileID))...)
	res, err := ms.Reserve(ctx, Reservation{
		Views:  1,
		Expiry: time.Hour,
		Files:  []DeclaredFile{{FileID: fileID, PaddedSize: 256}},
	})
	if err != nil {
		t.Fatalf("reserve: %v", err)
	}
	if err := ms.Complete(ctx, res.ID, res.CreatorToken, Completion{
		LookupHash: sha256Byte([]byte("lookup")),
		ReadHash:   sha256Byte([]byte("read")),
		Envelope:   []byte{0x01},
	}); err != nil {
		t.Fatalf("complete: %v", err)
	}
	if err := ms.MarkFileUploaded(ctx, res.ID, res.CreatorToken, fileID); err != nil {
		t.Fatalf("mark: %v", err)
	}

	// Before the read: no grants.
	ms.mu.Lock()
	if len(ms.grantsByID[string(res.ID)]) != 0 {
		t.Errorf("grants before read: %d, want 0", len(ms.grantsByID[string(res.ID)]))
	}
	ms.mu.Unlock()

	// Read: one envelope grant + one file grant = 2.
	if _, err := ms.Read(ctx, res.ID, []byte("read")); err != nil {
		t.Fatalf("read: %v", err)
	}
	ms.mu.Lock()
	got := len(ms.grantsByID[string(res.ID)])
	ms.mu.Unlock()
	if got != 2 {
		t.Errorf("grants after read: %d, want 2", got)
	}

	// Burn: grants deleted through the index.
	if err := ms.Burn(ctx, res.ID, res.ManageToken); err != nil {
		t.Fatalf("burn: %v", err)
	}
	ms.mu.Lock()
	if _, ok := ms.grantsByID[string(res.ID)]; ok {
		t.Error("grants index entry survived burn")
	}
	if len(ms.grants) != 0 {
		t.Errorf("grants after burn: %d, want 0", len(ms.grants))
	}
	ms.mu.Unlock()
}

func TestCaps(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name       string
		maxRecords int // 0 keeps the default cap
		fill       int
		expect     int
	}{
		{"default caps", 0, 100_000, 100_000},
		{"max records 3", 3, 3, 3},
		{"max records 1", 1, 1, 1},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			clk := &fakeClockSweep{now: time.Unix(0, 0)}
			ms := NewMemory(clk)
			if tc.maxRecords > 0 {
				ms.maxRecords = tc.maxRecords
			}
			ctx := context.Background()

			// Fill up to the cap.
			for range tc.fill {
				fileID := []byte("file")
				fileID = append(fileID, make([]byte, IDSize-len(fileID))...)
				res, err := ms.Reserve(ctx, Reservation{
					Views:  1,
					Expiry: time.Hour,
					Files:  []DeclaredFile{{FileID: fileID, PaddedSize: 256}},
				})
				if err != nil {
					t.Fatalf("reserve: %v", err)
				}
				if err := ms.Complete(ctx, res.ID, res.CreatorToken, Completion{
					LookupHash: sha256Byte([]byte("lookup")),
					ReadHash:   sha256Byte([]byte("read")),
					Envelope:   []byte{0x01},
				}); err != nil {
					t.Fatalf("complete: %v", err)
				}
				if err := ms.MarkFileUploaded(ctx, res.ID, res.CreatorToken, fileID); err != nil {
					t.Fatalf("mark: %v", err)
				}
			}
			// The next reserve must return ErrFull.
			if _, err := ms.Reserve(ctx, Reservation{Views: 1, Expiry: time.Hour}); !errors.Is(err, ErrFull) {
				t.Fatalf("reserve after cap: got %v, want ErrFull", err)
			}
			// The store holds exactly tc.fill records.
			ms.mu.Lock()
			n := len(ms.ids)
			ms.mu.Unlock()
			if n != tc.expect {
				t.Fatalf("records = %d, want %d", n, tc.expect)
			}
		})
	}
}
func TestCapsBytes(t *testing.T) {
	t.Parallel()

	t.Run("reserve over byte cap returns ErrFull", func(t *testing.T) {
		t.Parallel()
		clk := &fakeClockSweep{now: time.Unix(0, 0)}
		// Allow 512 bytes; declared padded 256 + envelope 1 = 257 fits.
		// A second reserve with declared 256 would need 257+256 = 513 > 512.
		ms := NewMemory(clk)
		ms.maxBytes = 512
		ctx := context.Background()

		fileID := []byte("file")
		fileID = append(fileID, make([]byte, IDSize-len(fileID))...)
		res, err := ms.Reserve(ctx, Reservation{
			Views:  1,
			Expiry: time.Hour,
			Files:  []DeclaredFile{{FileID: fileID, PaddedSize: 256}},
		})
		if err != nil {
			t.Fatalf("reserve: %v", err)
		}
		if err := ms.Complete(ctx, res.ID, res.CreatorToken, Completion{
			LookupHash: sha256Byte([]byte("lookup")),
			ReadHash:   sha256Byte([]byte("read")),
			Envelope:   []byte{0x01},
		}); err != nil {
			t.Fatalf("complete: %v", err)
		}
		if err := ms.MarkFileUploaded(ctx, res.ID, res.CreatorToken, fileID); err != nil {
			t.Fatalf("mark: %v", err)
		}
		// Second reserve: declared 256 exceeds remaining 255 bytes.
		if _, err := ms.Reserve(ctx, Reservation{Views: 1, Expiry: time.Hour, Files: []DeclaredFile{{FileID: fileID, PaddedSize: 256}}}); !errors.Is(err, ErrFull) {
			t.Fatalf("reserve over byte cap: got %v, want ErrFull", err)
		}
	})

	t.Run("the declared bytes are given back when the record dies", func(t *testing.T) {
		t.Parallel()
		clk := &fakeClockSweep{now: time.Unix(0, 0)}
		// 512 bytes: a 256-byte declared file plus a 1-byte envelope uses 257.
		// After the record dies, a 500-byte file must fit again; if the
		// declared part leaked, only 255 would be free and it would not.
		ms := NewMemory(clk)
		ms.maxBytes = 512
		ctx := context.Background()

		fileID := []byte("file")
		fileID = append(fileID, make([]byte, IDSize-len(fileID))...)
		res, err := ms.Reserve(ctx, Reservation{
			Views:  1,
			Expiry: time.Hour,
			Files:  []DeclaredFile{{FileID: fileID, PaddedSize: 256}},
		})
		if err != nil {
			t.Fatalf("reserve: %v", err)
		}
		if err := ms.Complete(ctx, res.ID, res.CreatorToken, Completion{
			LookupHash: sha256Byte([]byte("lookup")),
			ReadHash:   sha256Byte([]byte("read")),
			Envelope:   []byte{0x01},
		}); err != nil {
			t.Fatalf("complete: %v", err)
		}
		if err := ms.MarkFileUploaded(ctx, res.ID, res.CreatorToken, fileID); err != nil {
			t.Fatalf("mark: %v", err)
		}
		if err := ms.Burn(ctx, res.ID, res.ManageToken); err != nil {
			t.Fatalf("burn: %v", err)
		}
		if _, err := ms.Reserve(ctx, Reservation{
			Views:  1,
			Expiry: time.Hour,
			Files:  []DeclaredFile{{FileID: fileID, PaddedSize: 500}},
		}); err != nil {
			t.Fatalf("reserve after the burn: %v", err)
		}
	})

	t.Run("complete over byte cap returns ErrFull and leaves record untouched", func(t *testing.T) {
		t.Parallel()
		clk := &fakeClockSweep{now: time.Unix(0, 0)}
		// Max 32 bytes; envelope 33 > 32 returns ErrFull on Complete.
		ms := NewMemory(clk)
		ms.maxBytes = 32
		ctx := context.Background()

		// No declared files: the record becomes ready on Complete alone.
		res, err := ms.Reserve(ctx, Reservation{Views: 1, Expiry: time.Hour})
		if err != nil {
			t.Fatalf("reserve: %v", err)
		}
		// Envelope 33 exceeds the 32-byte cap.
		if err := ms.Complete(ctx, res.ID, res.CreatorToken, Completion{
			LookupHash: sha256Byte([]byte("lookup")),
			ReadHash:   sha256Byte([]byte("read")),
			Envelope:   make([]byte, 33),
		}); !errors.Is(err, ErrFull) {
			t.Fatalf("complete over byte cap: got %v, want ErrFull", err)
		}
		// The record is still pending (no receipt yet, so Status is ErrNotFound).
		if _, err := ms.Status(ctx, res.ID, res.ManageToken); !errors.Is(err, ErrNotFound) {
			t.Fatalf("status after failed complete: got %v, want ErrNotFound", err)
		}
		// A complete that fits now succeeds.
		if err := ms.Complete(ctx, res.ID, res.CreatorToken, Completion{
			LookupHash: sha256Byte([]byte("lookup")),
			ReadHash:   sha256Byte([]byte("read")),
			Envelope:   make([]byte, 32),
		}); err != nil {
			t.Fatalf("complete fitting: %v", err)
		}
		// Now the record is ready and Status works.
		st, err := ms.Status(ctx, res.ID, res.ManageToken)
		if err != nil {
			t.Fatalf("status after complete: %v", err)
		}
		if st.State != StateReady {
			t.Fatalf("state = %q, want %q", st.State, StateReady)
		}
	})
}

// TestReadyRecordExpiresWithoutTouch pins that a record which became ready
// and was never touched again is collected by the expiry heap alone: the
// janitor's reclaim must return its bytes and free its slot, or a
// long-running instance fills up and answers ErrFull forever (a ready
// record has no pending deadline left: its own expiresAt entry is the only
// one that fires).
func TestReadyRecordExpiresWithoutTouch(t *testing.T) {
	t.Parallel()

	clk := &fakeClockSweep{now: time.Unix(0, 0)}
	ms := NewMemory(clk)
	ms.maxRecords = 1
	ms.maxBytes = 512
	ctx := context.Background()

	fileID := []byte("file")
	fileID = append(fileID, make([]byte, IDSize-len(fileID))...)
	res, err := ms.Reserve(ctx, Reservation{
		Views:  1,
		Expiry: time.Hour,
		Files:  []DeclaredFile{{FileID: fileID, PaddedSize: 256}},
	})
	if err != nil {
		t.Fatalf("reserve: %v", err)
	}
	if err := ms.Complete(ctx, res.ID, res.CreatorToken, Completion{
		LookupHash: sha256Byte([]byte("lookup")),
		ReadHash:   sha256Byte([]byte("read")),
		Envelope:   []byte{0x01},
	}); err != nil {
		t.Fatalf("complete: %v", err)
	}
	if err := ms.MarkFileUploaded(ctx, res.ID, res.CreatorToken, fileID); err != nil {
		t.Fatalf("mark: %v", err)
	}

	// Nothing ever touches the ready record again.
	clk.advance(2 * time.Hour)
	if err := ms.ReclaimExpired(ctx); err != nil {
		t.Fatalf("reclaim: %v", err)
	}

	// The record, its bytes and its receipt are all gone: the receipt starts
	// when the secret becomes ready and dies at the expiry (§3.7), which the
	// sweep just collected.
	ms.check(t, "after-sweep", 0, 0, 0, 0)
	if got := ms.bytesInUse; got != 0 {
		t.Errorf("bytesInUse after the reclaim = %d, want 0", got)
	}
	// The slot and the bytes are back: a fresh reservation succeeds even
	// though nothing ever read the expired record.
	if _, err := ms.Reserve(ctx, Reservation{Views: 1, Expiry: time.Hour}); err != nil {
		t.Fatalf("reserve after the ready record expired: %v, want success", err)
	}
}

// TestGrantsShareOneEnvelope checks that reading a secret many times keeps one
// copy of its envelope, as the Valkey backend does, and that a caller cannot
// write to it.
func TestGrantsShareOneEnvelope(t *testing.T) {
	clk := &fakeClockSweep{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	s := NewMemory(clk)
	ctx := t.Context()
	res, err := s.Reserve(ctx, Reservation{Views: 3, Expiry: time.Hour})
	if err != nil {
		t.Fatalf("reserve: %v", err)
	}
	read := bytes.Repeat([]byte{0x77}, TokenSize)
	h := sha256.Sum256(read)
	if err := s.Complete(ctx, res.ID, res.CreatorToken, Completion{LookupHash: h[:], ReadHash: h[:], Envelope: []byte("envelope")}); err != nil {
		t.Fatalf("complete: %v", err)
	}
	first := &s.ids[string(res.ID)].envelope[0]
	for range 3 {
		rr, err := s.Read(ctx, res.ID, read)
		if err != nil {
			t.Fatalf("read: %v", err)
		}
		rr.Envelope[0] = 'X'
		again, err := s.Envelope(ctx, res.ID, rr.EnvelopeGrant.Token)
		if err != nil || string(again.Envelope) != "envelope" {
			t.Fatalf("re-fetch = %q, %v", again.Envelope, err)
		}
		again.Envelope[0] = 'X'
	}
	for _, g := range s.grants {
		if &g.envelope[0] != first {
			t.Fatal("a grant holds its own copy of the envelope")
		}
	}
}
