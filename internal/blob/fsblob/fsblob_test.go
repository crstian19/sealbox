package fsblob_test

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/crstian19/sealbox/internal/blob"
	"github.com/crstian19/sealbox/internal/blob/fsblob"
)

// blockingReader signals when Read is called, then blocks until close(release).
type blockingReader struct {
	started chan struct{}
	release chan struct{}
}

func (r *blockingReader) Read(_ []byte) (int, error) {
	close(r.started)
	<-r.release
	return 0, io.EOF
}

// TestPutDoesNotHoldGlobalLock verifies that a Put blocked on a slow reader
// does not block a concurrent Get or Put of a different key.
func TestPutDoesNotHoldGlobalLock(t *testing.T) {
	st := fsblob.New(t.TempDir())
	ctx := t.Context()

	keyA := "sb/AAAAAAAAAAAAAAAAAAAAAA/AAAAAAAAAAAAAAAAAAAAAA"
	keyB := "sb/u7u7u7u7u7u7u7u7u7u7uw/u7u7u7u7u7u7u7u7u7u7uw"
	keyC := "sb/zMzMzMzMzMzMzMzMzMzMzA/zMzMzMzMzMzMzMzMzMzMzA"

	// Store keyB first so Get(keyB) has something to read.
	dataB := []byte("payload-b")
	if err := st.Put(ctx, keyB, bytes.NewReader(dataB), int64(len(dataB))); err != nil {
		t.Fatal(err)
	}

	slow := &blockingReader{
		started: make(chan struct{}),
		release: make(chan struct{}),
	}

	// Start Put(keyA) with the slow reader in a goroutine.
	putDone := make(chan error, 1)
	go func() {
		putDone <- st.Put(ctx, keyA, slow, 1024)
	}()

	// Wait until the slow Put is actually reading (channel, no sleep).
	<-slow.started

	// A Get of keyB must complete while keyA's Put is blocked.
	getDone := make(chan error, 1)
	go func() {
		r, _, err := st.Get(ctx, keyB, 0)
		if err != nil {
			getDone <- err
			return
		}
		defer func() { _ = r.Close() }()
		_, err = io.ReadAll(r)
		getDone <- err
	}()

	// A Put of keyC must also complete while keyA's Put is blocked.
	putCDone := make(chan error, 1)
	go func() {
		dataC := []byte("payload-c")
		putCDone <- st.Put(ctx, keyC, bytes.NewReader(dataC), int64(len(dataC)))
	}()

	timeout := time.After(5 * time.Second)
	select {
	case err := <-getDone:
		if err != nil {
			t.Errorf("Get while Put blocked: %v", err)
		}
	case <-timeout:
		t.Fatal("Get blocked by a slow Put of another key (global lock still held)")
	}
	select {
	case err := <-putCDone:
		if err != nil {
			t.Errorf("Put of another key while blocked: %v", err)
		}
	case <-timeout:
		t.Fatal("Put of another key blocked by a slow Put (global lock still held)")
	}

	// Release the slow reader.
	close(slow.release)
	select {
	case <-putDone: //nolint:errcheck // result unused; the concurrency property already passed
	case <-time.After(2 * time.Second):
		t.Log("slow Put did not finish (expected with a slow reader)")
	}
}

// TestPutRoundTrip verifies a basic put/get works.
func TestPutRoundTrip(t *testing.T) {
	st := fsblob.New(t.TempDir())
	ctx := t.Context()

	key := "sb/AAAAAAAAAAAAAAAAAAAAAA/AAAAAAAAAAAAAAAAAAAAAA"
	data := []byte("round-trip")
	if err := st.Put(ctx, key, bytes.NewReader(data), int64(len(data))); err != nil {
		t.Fatal(err)
	}
	r, size, err := st.Get(ctx, key, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	if size != int64(len(data)) {
		t.Fatalf("size = %d, want %d", size, len(data))
	}
	got, _ := io.ReadAll(r)
	if !bytes.Equal(got, data) {
		t.Fatalf("got %q, want %q", got, data)
	}
}

// TestDeleteRemovesEmptyDirs verifies that deleting a blob removes the empty
// sb/<id> directory left behind.
func TestDeleteRemovesEmptyDirs(t *testing.T) {
	dir := t.TempDir()
	st := fsblob.New(dir)
	ctx := t.Context()

	sid := "AAAAAAAAAAAAAAAAAAAAAA"
	fid := "AAAAAAAAAAAAAAAAAAAAAA"
	key := "sb/" + sid + "/" + fid
	if err := st.Put(ctx, key, bytes.NewReader([]byte("x")), 1); err != nil {
		t.Fatal(err)
	}

	secretdir := filepath.Join(dir, "sb", sid)
	if _, err := os.Stat(secretdir); err != nil {
		t.Fatalf("secret dir missing after Put: %v", err)
	}

	if err := st.Delete(ctx, key); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(secretdir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("secret dir still present after Delete: %v", err)
	}
}

// TestRemoveStaleTemp verifies stale temp files are removed and fresh ones,
// which an upload may still be writing, are kept.
func TestRemoveStaleTemp(t *testing.T) {
	dir := t.TempDir()
	st := fsblob.New(dir)

	// Create a stale temp file directly.
	stale := filepath.Join(dir, ".blob-tmp-stale")
	if err := os.WriteFile(stale, []byte("stale"), 0600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(stale, old, old); err != nil {
		t.Fatal(err)
	}

	fresh := filepath.Join(dir, ".blob-tmp-fresh")
	if err := os.WriteFile(fresh, []byte("fresh"), 0600); err != nil {
		t.Fatal(err)
	}

	if err := st.RemoveStaleTemp(); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(stale); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("stale temp file still present: %v", err)
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Errorf("fresh temp file removed: %v", err)
	}
}

// TestExactSizeMismatchLeavesNoBlob verifies a failed Put leaves nothing.
func TestExactSizeMismatchLeavesNoBlob(t *testing.T) {
	st := fsblob.New(t.TempDir())
	ctx := t.Context()

	key := "sb/AAAAAAAAAAAAAAAAAAAAAA/AAAAAAAAAAAAAAAAAAAAAA"
	err := st.Put(ctx, key, bytes.NewReader([]byte("short")), 100)
	if !errors.Is(err, blob.ErrSizeMismatch) {
		t.Fatalf("want ErrSizeMismatch, got %v", err)
	}
	_, _, err = st.Get(ctx, key, 0)
	if !errors.Is(err, blob.ErrNotFound) {
		t.Fatalf("blob stored after size mismatch: %v", err)
	}
}
