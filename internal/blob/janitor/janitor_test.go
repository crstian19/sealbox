// Package janitor holds the tests for the blob janitor.
package janitor

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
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
	// reclaims counts the sweeps that asked the store to free the bytes of
	// expired records (§9).
	reclaims int
}

// ReclaimExpired implements store.Reclaimer.
func (f *fakeStore) ReclaimExpired(context.Context) error {
	f.reclaims++
	return nil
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
func (f *fakeStore) AdminBurn(_ context.Context, _ store.ID) error                     { return nil }
func (f *fakeStore) FileGrant(_ context.Context, _ store.ID, _ []byte, _ []byte) error { return nil }
func (f *fakeStore) HasTombstone(_ context.Context, id store.ID) (bool, error) {
	return f.tombstoneIDs[string(id)], nil
}
func (f *fakeStore) Exists(_ context.Context, id store.ID) (bool, error) {
	return f.liveIDs[string(id)], nil
}
func (f *fakeStore) PendingUpload(_ context.Context, _ store.ID, _ []byte, _ []byte) (store.PendingUpload, error) {
	return store.PendingUpload{}, nil
}
func (f *fakeStore) ExtendUpload(_ context.Context, _ store.ID, _ []byte, _ []byte) (store.PendingUpload, error) {
	return store.PendingUpload{}, nil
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

	j := New(bs, st, &fakeRequests{}, time.Hour, slog.New(slog.NewTextHandler(io.Discard, nil)))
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

// TestJanitorReclaimsExpiredBytes verifies that a sweep frees the declared
// bytes of records that expired while no operation touched them (§9): the
// janitor is what makes the account current on a quiet instance.
func TestJanitorReclaimsExpiredBytes(t *testing.T) {
	st := &fakeStore{liveIDs: map[string]bool{}, tombstoneIDs: map[string]bool{}}
	reqs := &fakeRequests{liveIDs: map[string]bool{}, tombstoneIDs: map[string]bool{}}
	j := New(fsblob.New(t.TempDir()), st, reqs, time.Hour, slog.New(slog.NewTextHandler(io.Discard, nil)))
	j.sweep()
	if st.reclaims != 1 {
		t.Errorf("secret store reclaimed %d times, want 1", st.reclaims)
	}
	if reqs.reclaims != 1 {
		t.Errorf("request store reclaimed %d times, want 1", reqs.reclaims)
	}
}

// fakeRequests is a janitor.RequestChecker with injected state.
type fakeRequests struct {
	liveIDs      map[string]bool
	tombstoneIDs map[string]bool
	// abandoned maps "<id>|<file-id>" to whether the grace window of a lapsed
	// response reservation has passed.
	abandoned map[string]bool
	// reclaims counts the sweeps that asked the request store to free the
	// bytes of expired records (§9).
	reclaims int
}

// ReclaimExpired implements store.Reclaimer.
func (f *fakeRequests) ReclaimExpired(context.Context) error {
	f.reclaims++
	return nil
}

func (f *fakeRequests) ExistsRequest(_ context.Context, id store.ID) (bool, error) {
	return f.liveIDs[string(id)], nil
}

func (f *fakeRequests) HasRequestTombstone(_ context.Context, id store.ID) (bool, error) {
	return f.tombstoneIDs[string(id)], nil
}

func (f *fakeRequests) AbandonedResponseFile(_ context.Context, id store.ID, fileID []byte) (bool, error) {
	return f.abandoned[string(id)+"|"+string(fileID)], nil
}

// requestBlobCase is one blob of the janitor tests: the id and file id of the
// key, the request store state around it and whether the sweep must keep it.
type requestBlobCase struct {
	name  string
	id    []byte
	file  []byte
	keep  bool
	alive bool
	// tombstone marks a request that was read less than GrantTTL ago.
	tombstone bool
	// abandoned marks a file of a lapsed reservation whose grace passed.
	abandoned bool
}

// TestJanitorCollectsAbandonedClaimBlobs verifies which request blobs a sweep
// deletes and which it keeps (§4.3, §6.2): a lapsed claim's blobs are
// collected once the grace window passed, while a live claim, a completed
// response, a download grant and a blob still inside the grace window keep
// theirs.
func TestJanitorCollectsAbandonedClaimBlobs(t *testing.T) {
	ctx := context.Background()
	bs := fsblob.New(t.TempDir())

	// Every case gets its own file id: the response of one request declares
	// several files, and a sweep decides per blob.
	cases := []requestBlobCase{
		{name: "live claim keeps its blob", id: bytes.Repeat([]byte{0x01}, 16), file: bytes.Repeat([]byte{0xA1}, 16), keep: true, alive: true},
		{name: "completed response keeps its blob", id: bytes.Repeat([]byte{0x02}, 16), file: bytes.Repeat([]byte{0xA2}, 16), keep: true, alive: true},
		{name: "blob inside the grace window is kept", id: bytes.Repeat([]byte{0x03}, 16), file: bytes.Repeat([]byte{0xA3}, 16), keep: true, alive: true},
		{name: "download grant keeps its blob", id: bytes.Repeat([]byte{0x05}, 16), file: bytes.Repeat([]byte{0xA5}, 16), keep: true, tombstone: true},
		{name: "expired request's blob is deleted", id: bytes.Repeat([]byte{0x06}, 16), file: bytes.Repeat([]byte{0xA6}, 16), keep: false},
		// The lapsed claim declared two files: a sweep deletes both.
		{name: "lapsed claim's blob is deleted", id: bytes.Repeat([]byte{0x04}, 16), file: bytes.Repeat([]byte{0xA4}, 16), keep: false, alive: true, abandoned: true},
		{name: "another file of the same lapsed claim is deleted", id: bytes.Repeat([]byte{0x04}, 16), file: bytes.Repeat([]byte{0xA7}, 16), keep: false, alive: true, abandoned: true},
	}

	requests := &fakeRequests{
		liveIDs:      map[string]bool{},
		tombstoneIDs: map[string]bool{},
		abandoned:    map[string]bool{},
	}
	secrets := &fakeStore{liveIDs: map[string]bool{}, tombstoneIDs: map[string]bool{}}
	for _, tc := range cases {
		key, err := blob.NewKey(tc.id, tc.file)
		if err != nil {
			t.Fatal(err)
		}
		if err := bs.Put(ctx, key.String(), bytes.NewReader([]byte("x")), 1); err != nil {
			t.Fatal(err)
		}
		if tc.alive {
			requests.liveIDs[string(tc.id)] = true
		}
		if tc.tombstone {
			requests.tombstoneIDs[string(tc.id)] = true
		}
		if tc.abandoned {
			requests.abandoned[string(tc.id)+"|"+string(tc.file)] = true
		}
	}

	j := New(bs, secrets, requests, time.Hour, slog.New(slog.NewTextHandler(io.Discard, nil)))
	j.sweep()

	for _, tc := range cases {
		key, err := blob.NewKey(tc.id, tc.file)
		if err != nil {
			t.Fatal(err)
		}
		_, _, err = bs.Get(ctx, key.String(), 0)
		if tc.keep && err != nil {
			t.Errorf("%s: blob was deleted: %v", tc.name, err)
		}
		if !tc.keep && !errors.Is(err, blob.ErrNotFound) {
			t.Errorf("%s: blob was kept, err=%v", tc.name, err)
		}
	}
}

// TestJanitorKeepsRequestBlobs verifies that the janitor does not treat a
// response blob as a secret orphan: both flows share the blob key shape
// "sb/<id>/<file-id>" (§4.3, §6.2).
func TestJanitorKeepsRequestBlobs(t *testing.T) {
	ctx := context.Background()
	bs := fsblob.New(t.TempDir())

	liveID := bytes.Repeat([]byte{0x11}, 16)
	readID := bytes.Repeat([]byte{0x22}, 16)
	orphanID := bytes.Repeat([]byte{0x33}, 16)
	fileID := bytes.Repeat([]byte{0xAA}, 16)
	for _, sid := range [][]byte{liveID, readID, orphanID} {
		key, err := blob.NewKey(sid, fileID)
		if err != nil {
			t.Fatal(err)
		}
		if err := bs.Put(ctx, key.String(), bytes.NewReader([]byte("x")), 1); err != nil {
			t.Fatal(err)
		}
	}

	// No secret knows these ids; the request store does.
	secrets := &fakeStore{liveIDs: map[string]bool{}, tombstoneIDs: map[string]bool{}}
	requests := &fakeRequests{
		liveIDs:      map[string]bool{string(liveID): true},
		tombstoneIDs: map[string]bool{string(readID): true},
	}
	j := New(bs, secrets, requests, time.Hour, slog.New(slog.NewTextHandler(io.Discard, nil)))
	j.sweep()

	for _, tc := range []struct {
		name string
		id   []byte
		keep bool
	}{
		{"live request", liveID, true},
		{"read request with grants", readID, true},
		{"orphan", orphanID, false},
	} {
		key, err := blob.NewKey(tc.id, fileID)
		if err != nil {
			t.Fatal(err)
		}
		_, _, err = bs.Get(ctx, key.String(), 0)
		if tc.keep && err != nil {
			t.Errorf("%s: blob was deleted: %v", tc.name, err)
		}
		if !tc.keep && !errors.Is(err, blob.ErrNotFound) {
			t.Errorf("%s: blob was kept, err=%v", tc.name, err)
		}
	}
}

// TestJanitorRemovesStaleTempFiles verifies the sweep collects temp files a
// crashed upload left behind: a stale one goes, a fresh one stays (an upload
// may still be writing it) and a committed blob is never touched (§6.2).
func TestJanitorRemovesStaleTempFiles(t *testing.T) {
	dir := t.TempDir()
	bs := fsblob.New(dir)
	ctx := context.Background()

	secretID := bytes.Repeat([]byte{0x11}, 16)
	fileID := bytes.Repeat([]byte{0x22}, 16)
	key, err := blob.NewKey(secretID, fileID)
	if err != nil {
		t.Fatal(err)
	}
	if err := bs.Put(ctx, key.String(), bytes.NewReader([]byte("blob")), 4); err != nil {
		t.Fatal(err)
	}

	// Temp files land next to their target (Put writes them in the target's
	// own directory) and a crash leaves them there.
	targetDir := filepath.Join(dir, filepath.Dir(filepath.FromSlash(key.String())))
	stale := filepath.Join(targetDir, ".blob-tmp-stale")
	if err := os.WriteFile(stale, []byte("stale"), 0600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(stale, old, old); err != nil {
		t.Fatal(err)
	}
	fresh := filepath.Join(targetDir, ".blob-tmp-fresh")
	if err := os.WriteFile(fresh, []byte("fresh"), 0600); err != nil {
		t.Fatal(err)
	}

	st := &fakeStore{liveIDs: map[string]bool{string(secretID): true}}
	j := New(bs, st, &fakeRequests{}, time.Hour, slog.New(slog.NewTextHandler(io.Discard, nil)))
	j.sweep()

	if _, err := os.Stat(stale); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("stale temp file survived the sweep: %v", err)
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Errorf("fresh temp file was removed: %v", err)
	}
	if _, _, err := bs.Get(ctx, key.String(), 0); err != nil {
		t.Errorf("committed blob was touched: %v", err)
	}
}
