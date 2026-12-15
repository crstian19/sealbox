package store

// The deadline edge of the stored-bytes account (§9) in the in-memory
// backend. The secret store and the request store of one instance share one
// account under their own mutexes, so the account can free a record's bytes
// while the store that owns the record still sees it alive: the same
// interleaving two Valkey replicas reach through their clocks. A transition
// that would grow the record's life (the pending window to the expiry) must
// find its entry in the account first; when the entry is gone the bytes are
// already back and the call answers the uniform not-found, leaving the record
// pending (not ready, not answered).

import (
	"bytes"
	"errors"
	"testing"
	"time"
)

// storedInstance builds the two stores of one instance on one clock and one
// account, plus the account itself.
func storedInstance(t *testing.T) (*fakeClockSweep, *StoredBytes, *MemStore, RequestStore) {
	t.Helper()
	clk := &fakeClockSweep{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	stored := NewStoredBytes(1 << 20)
	return clk, stored, NewMemoryWithStoredBytes(clk, stored), NewRequestMemoryWithStoredBytes(clk, stored)
}

// TestCompleteAfterTheAccountLostTheEntry pins that a Complete whose account
// entry the sweep already freed answers not found and leaves the record
// pending. Under the old code the ready transition went through with the
// record's bytes outside the counter, for the rest of the record's life.
func TestCompleteAfterTheAccountLostTheEntry(t *testing.T) {
	clk, stored, ms, _ := storedInstance(t)
	ctx := t.Context()
	const amount uint64 = 4096
	fileID := bytes.Repeat([]byte{0x5A}, IDSize)

	res, err := ms.Reserve(ctx, Reservation{
		Views:  1,
		Expiry: 24 * time.Hour,
		Files:  []DeclaredFile{{FileID: fileID, PaddedSize: amount}},
	})
	if err != nil {
		t.Fatalf("reserve: %v", err)
	}
	// The upload is what lets Complete make the record ready: that transition
	// is the one that grows the record's life and moves the account entry.
	if err := ms.MarkFileUploaded(ctx, res.ID, res.CreatorToken, fileID); err != nil {
		t.Fatalf("mark uploaded: %v", err)
	}

	// The sweep runs at the pending deadline while this store's clock still
	// reads the reservation as live: the bytes are back, the record is not.
	stored.reclaim(clk.Now().Add(PendingTTL))
	if got := stored.total(); got != 0 {
		t.Fatalf("account total = %d, want 0 after the sweep", got)
	}

	err = ms.Complete(ctx, res.ID, res.CreatorToken, Completion{
		LookupHash: sha256Byte([]byte("lookup")),
		ReadHash:   sha256Byte([]byte("read")),
		Envelope:   []byte{0x01, 0x02},
	})
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("complete after the sweep = %v, want ErrNotFound", err)
	}

	rec := ms.ids[string(res.ID)]
	if rec == nil {
		t.Fatal("the record is gone: a refused transition must not delete it")
	}
	if rec.state != StatePending {
		t.Fatalf("state = %v, want pending: the record grew its life outside the counter", rec.state)
	}
	if rec.completed {
		t.Fatal("the record was completed: a lost entry must leave it untouched")
	}
	if got := stored.total(); got != 0 {
		t.Fatalf("account total = %d, want 0: the lost entry came back", got)
	}
}

// TestMarkFileUploadedAfterTheAccountLostTheEntry is the same edge through the
// other ready transition: the upload that completes a record grows its life,
// so it must find the account entry too.
func TestMarkFileUploadedAfterTheAccountLostTheEntry(t *testing.T) {
	clk, stored, ms, _ := storedInstance(t)
	ctx := t.Context()
	const amount uint64 = 4096
	fileID := bytes.Repeat([]byte{0x5A}, IDSize)

	res, err := ms.Reserve(ctx, Reservation{
		Views:  1,
		Expiry: 24 * time.Hour,
		Files:  []DeclaredFile{{FileID: fileID, PaddedSize: amount}},
	})
	if err != nil {
		t.Fatalf("reserve: %v", err)
	}
	if err := ms.Complete(ctx, res.ID, res.CreatorToken, Completion{
		LookupHash: sha256Byte([]byte("lookup")),
		ReadHash:   sha256Byte([]byte("read")),
		Envelope:   []byte{0x01, 0x02},
	}); err != nil {
		t.Fatalf("complete: %v", err)
	}

	stored.reclaim(clk.Now().Add(PendingTTL))

	err = ms.MarkFileUploaded(ctx, res.ID, res.CreatorToken, fileID)
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("mark uploaded after the sweep = %v, want ErrNotFound", err)
	}

	rec := ms.ids[string(res.ID)]
	if rec == nil {
		t.Fatal("the record is gone: a refused transition must not delete it")
	}
	if rec.state != StatePending {
		t.Fatalf("state = %v, want pending: the record grew its life outside the counter", rec.state)
	}
	if len(rec.files) != 1 || rec.files[0].uploaded {
		t.Fatal("the file was marked uploaded: a lost entry must leave the record untouched")
	}
	if got := stored.total(); got != 0 {
		t.Fatalf("account total = %d, want 0: the lost entry came back", got)
	}
}

// TestCompleteResponseAfterTheAccountLostTheEntry is the same edge in the
// request flow, where the record always exists: the answered response lives
// until the request expiry, so its entry must be in the account first.
func TestCompleteResponseAfterTheAccountLostTheEntry(t *testing.T) {
	clk, stored, _, reqs := storedInstance(t)
	ctx := t.Context()
	const amount uint64 = 4096
	fileID := bytes.Repeat([]byte{0x6B}, IDSize)
	respond := bytes.Repeat([]byte{0x22}, TokenSize)

	res, err := reqs.ReserveRequest(ctx)
	if err != nil {
		t.Fatalf("reserve request: %v", err)
	}
	if err := reqs.CompleteRequest(ctx, res.ID, res.CreatorToken, RequestCompletion{
		PK:          bytes.Repeat([]byte{0x42}, XWingPublicKeySize),
		ReadHash:    sha256Byte([]byte("read")),
		RespondHash: sha256Byte(respond),
		TTL:         24 * time.Hour,
	}); err != nil {
		t.Fatalf("complete request: %v", err)
	}
	files := []DeclaredFile{{FileID: fileID, PaddedSize: amount}}
	upload, err := reqs.ReserveResponse(ctx, res.ID, respond, files, 0, PendingTTL)
	if err != nil {
		t.Fatalf("reserve response: %v", err)
	}
	if err := reqs.MarkResponseFileUploaded(ctx, res.ID, upload.UploadToken, fileID); err != nil {
		t.Fatalf("mark response file: %v", err)
	}

	stored.reclaim(clk.Now().Add(PendingTTL))

	err = reqs.CompleteResponse(ctx, res.ID, upload.UploadToken, []byte{0x01, 0x02})
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("complete response after the sweep = %v, want ErrNotFound", err)
	}

	rec := reqs.(*reqMemStore).reqs[string(res.ID)]
	if rec == nil {
		t.Fatal("the request is gone: a refused transition must not delete it")
	}
	if rec.state != RequestStateResponding {
		t.Fatalf("state = %v, want responding: the response grew its life outside the counter", rec.state)
	}
	if len(rec.envelope) != 0 {
		t.Fatal("the envelope was stored: a lost entry must leave the record untouched")
	}
	if got := stored.total(); got != 0 {
		t.Fatalf("account total = %d, want 0: the lost entry came back", got)
	}
}
