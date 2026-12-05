package store

import (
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
	ms := NewMemory(clk).(*memStore)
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
func (s *memStore) check(t *testing.T, phase string, ids, receipts, tombstones, grants int) {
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
	ms := NewMemory(clk).(*memStore)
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

// TestReadRandFailureSpendsNoView tests fix 7: Read generates every random
// grant token before spending the view, so a randomBytes failure spends no
// view and leaves no partial grants.
func TestReadRandFailureSpendsNoView(t *testing.T) {
	t.Parallel()

	clk := &fakeClockSweep{now: time.Unix(0, 0)}
	ms := NewMemory(clk).(*memStore)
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
	readToken := []byte("read")
	if err := ms.Complete(ctx, res.ID, res.CreatorToken, Completion{
		LookupHash: sha256Byte([]byte("lookup")),
		ReadHash:   sha256Byte(readToken),
		Envelope:   []byte{0x01},
	}); err != nil {
		t.Fatalf("complete: %v", err)
	}
	if err := ms.MarkFileUploaded(ctx, res.ID, res.CreatorToken, fileID); err != nil {
		t.Fatalf("mark: %v", err)
	}

	// Fail the first randomBytes call after Reserve/Complete/Mark (the first
	// call in Read is the envelope grant).
	ms.mu.Lock()
	ms.randFail = func(int) error { return errors.New("rand fail") }
	ms.mu.Unlock()

	// Read fails.
	if _, err := ms.Read(ctx, res.ID, readToken); err == nil {
		t.Fatal("read with rand failure: got nil, want error")
	}

	// The view was NOT spent: status still shows views left.
	st, err := ms.Status(ctx, res.ID, res.ManageToken)
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if st.ViewsLeft != 1 {
		t.Errorf("views left = %d, want 1", st.ViewsLeft)
	}

	// No partial grants: the index is empty.
	ms.mu.Lock()
	if _, ok := ms.grantsByID[res.ID.String()]; ok {
		t.Error("partial grants left after rand failure")
	}
	ms.mu.Unlock()

	// Clear the hook: a normal read now works and spends the view.
	ms.mu.Lock()
	ms.randFail = nil
	ms.mu.Unlock()
	if _, err := ms.Read(ctx, res.ID, readToken); err != nil {
		t.Fatalf("read after clearing randFail: %v", err)
	}
	st, err = ms.Status(ctx, res.ID, res.ManageToken)
	if err != nil {
		t.Fatalf("status after read: %v", err)
	}
	if st.ViewsLeft != 0 {
		t.Errorf("views left = %d, want 0", st.ViewsLeft)
	}
}

func TestCaps(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		opts   []MemoryOption
		fill   int
		expect int
	}{
		{"default caps", nil, 100_000, 100_000},
		{"max records 3", []MemoryOption{WithMaxRecords(3)}, 3, 3},
		{"max records 1", []MemoryOption{WithMaxRecords(1)}, 1, 1},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			clk := &fakeClockSweep{now: time.Unix(0, 0)}
			ms := NewMemory(clk, tc.opts...).(*memStore)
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
		ms := NewMemory(clk, WithMaxBytes(512)).(*memStore)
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

	t.Run("complete over byte cap returns ErrFull and leaves record untouched", func(t *testing.T) {
		t.Parallel()
		clk := &fakeClockSweep{now: time.Unix(0, 0)}
		// Max 32 bytes; envelope 33 > 32 returns ErrFull on Complete.
		ms := NewMemory(clk, WithMaxBytes(32)).(*memStore)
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
