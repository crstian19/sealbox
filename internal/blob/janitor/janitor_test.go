// Package janitor holds the tests for the blob janitor.
package janitor

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/crstian19/sealbox/internal/blob"
	"github.com/crstian19/sealbox/internal/blob/fsblob"
	"github.com/crstian19/sealbox/internal/store"
)

// fakeStore is a store.Store that tracks which ids are live and which have
// tombstones. Tests inject their state.
type fakeStore struct {
	liveIDs      map[string]bool
	tombstoneIDs map[string]bool
}

func (f *fakeStore) Reserve(_ context.Context, _ store.Reservation) (store.Reserved, error) {
	return store.Reserved{}, nil
}
func (f *fakeStore) Complete(_ context.Context, _ store.ID, _ []byte, _ store.Completion) error {
	return nil
}
func (f *fakeStore) MarkFileUploaded(_ context.Context, _ store.ID, _ []byte, _ []byte) error {
	return nil
}
func (f *fakeStore) Meta(_ context.Context, _ store.ID, _ []byte) (store.Meta, error) {
	return store.Meta{}, nil
}
func (f *fakeStore) Read(_ context.Context, _ store.ID, _ []byte) (store.ReadResult, error) {
	return store.ReadResult{}, nil
}
func (f *fakeStore) Envelope(_ context.Context, _ store.ID, _ []byte) (store.EnvelopeResult, error) {
	return store.EnvelopeResult{}, nil
}
func (f *fakeStore) Status(_ context.Context, _ store.ID, _ []byte) (store.Status, error) {
	return store.Status{}, nil
}
func (f *fakeStore) Burn(_ context.Context, _ store.ID, _ []byte) error                { return nil }
func (f *fakeStore) FileGrant(_ context.Context, _ store.ID, _ []byte, _ []byte) error { return nil }
func (f *fakeStore) HasTombstone(_ context.Context, id store.ID) (bool, error) {
	return f.tombstoneIDs[string(id)], nil
}
func (f *fakeStore) Exists(_ context.Context, id store.ID) (bool, error) {
	return f.liveIDs[string(id)], nil
}
func (f *fakeStore) DeclaredFilePaddedSize(_ context.Context, _ store.ID, _ []byte, _ []byte) (uint64, error) {
	return 0, nil
}

// TestJanitorSweep verifies that the janitor deletes blobs whose secret has
// neither a live record nor a live tombstone.
func TestJanitorSweep(t *testing.T) {
	tmpDir := t.TempDir()
	bs := fsblob.New(tmpDir)
	ctx := context.Background()

	// Put blobs for three secrets:
	// secretID1 (all zeros) — live record
	// secretID2 (all 0xBB) — tombstone
	// secretID3 (all 0xCC) — orphaned
	secretID1 := make([]byte, 16)
	secretID2 := bytes.Repeat([]byte{0xBB}, 16)
	secretID3 := bytes.Repeat([]byte{0xCC}, 16)
	fileID1 := bytes.Repeat([]byte{0xAA}, 16)

	for _, sid := range [][]byte{secretID1, secretID2, secretID3} {
		key, err := blob.NewKey(sid, fileID1)
		if err != nil {
			t.Fatal(err)
		}
		if err := bs.Put(ctx, key.String(), bytes.NewReader([]byte("x")), 1); err != nil {
			t.Fatal(err)
		}
	}

	// fakeStore: secretID1 live, secretID2 tombstoned, secretID3 orphaned.
	st := &fakeStore{
		liveIDs:      map[string]bool{string(secretID1): true},
		tombstoneIDs: map[string]bool{string(secretID2): true},
	}

	j := New(bs, st, time.Hour, slog.New(slog.NewTextHandler(io.Discard, nil)))
	j.sweep()

	// secretID1 blob kept (live record).
	key1, _ := blob.NewKey(secretID1, fileID1)
	_, _, err := bs.Get(ctx, key1.String(), 0)
	if err != nil {
		t.Errorf("blob of live secret should be kept: %v", err)
	}

	// secretID2 blob kept (tombstone).
	key2, _ := blob.NewKey(secretID2, fileID1)
	_, _, err = bs.Get(ctx, key2.String(), 0)
	if err != nil {
		t.Errorf("blob of tombstoned secret should be kept: %v", err)
	}

	// secretID3 blob deleted (orphaned).
	key3, _ := blob.NewKey(secretID3, fileID1)
	_, _, err = bs.Get(ctx, key3.String(), 0)
	if !errors.Is(err, blob.ErrNotFound) {
		t.Errorf("orphaned blob should be deleted, got err=%v", err)
	}
}
