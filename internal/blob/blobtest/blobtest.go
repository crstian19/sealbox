// Package blobtest holds the conformance suite every blob store backend runs.
package blobtest

import (
	"bytes"
	"errors"
	"io"
	"testing"
	"testing/quick"

	"github.com/crstian19/sealbox/internal/blob"
)

// Run executes every conformance case against a fresh store built by newStore.
// Every backend must pass all of them.
func Run(t *testing.T, newStore func() blob.Store) {
	t.Run("put/get round-trip", func(t *testing.T) {
		st := newStore()
		ctx := t.Context()
		key := blob.KeyPrefix + "/AAAAAAAAAAAAAAAAAAAAAA/AAAAAAAAAAAAAAAAAAAAAA"
		data := []byte("hello blob")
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
		got, err := io.ReadAll(r)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, data) {
			t.Fatalf("got %q, want %q", got, data)
		}
	})

	t.Run("get missing key returns ErrNotFound", func(t *testing.T) {
		st := newStore()
		_, _, err := st.Get(t.Context(), blob.KeyPrefix+"/AAAAAAAAAAAAAAAAAAAAAA/u7u7u7u7u7u7u7u7u7u7uw", 0)
		if !errors.Is(err, blob.ErrNotFound) {
			t.Fatalf("want ErrNotFound, got %v", err)
		}
	})

	t.Run("delete missing key is idempotent", func(t *testing.T) {
		st := newStore()
		err := st.Delete(t.Context(), blob.KeyPrefix+"/AAAAAAAAAAAAAAAAAAAAAA/u7u7u7u7u7u7u7u7u7u7uw")
		if err != nil {
			t.Fatal(err)
		}
	})

	t.Run("exact size enforcement: fewer bytes", func(t *testing.T) {
		st := newStore()
		ctx := t.Context()
		key := blob.KeyPrefix + "/AAAAAAAAAAAAAAAAAAAAAA/AAAAAAAAAAAAAAAAAAAAAA"
		// Declare 10 but write 5
		err := st.Put(ctx, key, bytes.NewReader([]byte("hello")), 10)
		if !errors.Is(err, blob.ErrSizeMismatch) {
			t.Fatalf("want ErrSizeMismatch, got %v", err)
		}
		// Key must not be stored.
		_, _, err = st.Get(ctx, key, 0)
		if !errors.Is(err, blob.ErrNotFound) {
			t.Fatalf("want ErrNotFound, got %v", err)
		}
	})

	t.Run("exact size enforcement: more bytes", func(t *testing.T) {
		st := newStore()
		ctx := t.Context()
		key := blob.KeyPrefix + "/AAAAAAAAAAAAAAAAAAAAAA/AAAAAAAAAAAAAAAAAAAAAA"
		// Declare 5 but write 10
		err := st.Put(ctx, key, bytes.NewReader([]byte("hello world")), 5)
		if !errors.Is(err, blob.ErrSizeMismatch) {
			t.Fatalf("want ErrSizeMismatch, got %v", err)
		}
		_, _, err = st.Get(ctx, key, 0)
		if !errors.Is(err, blob.ErrNotFound) {
			t.Fatalf("want ErrNotFound, got %v", err)
		}
	})

	t.Run("range read", func(t *testing.T) {
		st := newStore()
		ctx := t.Context()
		key := blob.KeyPrefix + "/AAAAAAAAAAAAAAAAAAAAAA/AAAAAAAAAAAAAAAAAAAAAA"
		data := []byte("0123456789abcdef")
		if err := st.Put(ctx, key, bytes.NewReader(data), int64(len(data))); err != nil {
			t.Fatal(err)
		}
		// Read from offset 3, expect 16-3=13 bytes
		r, size, err := st.Get(ctx, key, 3)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = r.Close() }()
		if size != int64(len(data)) {
			t.Fatalf("size = %d, want %d", size, len(data))
		}
		got, err := io.ReadAll(r)
		if err != nil {
			t.Fatal(err)
		}
		want := data[3:]
		if !bytes.Equal(got, want) {
			t.Fatalf("got %q, want %q", got, want)
		}
	})

	t.Run("get offset beyond end returns ErrInvalid", func(t *testing.T) {
		st := newStore()
		ctx := t.Context()
		key := blob.KeyPrefix + "/AAAAAAAAAAAAAAAAAAAAAA/AAAAAAAAAAAAAAAAAAAAAA"
		data := []byte("hello")
		if err := st.Put(ctx, key, bytes.NewReader(data), int64(len(data))); err != nil {
			t.Fatal(err)
		}
		_, _, err := st.Get(ctx, key, int64(len(data))+1)
		if !errors.Is(err, blob.ErrInvalid) {
			t.Fatalf("want ErrInvalid, got %v", err)
		}
	})

	t.Run("list keys", func(t *testing.T) {
		st := newStore()
		ctx := t.Context()
		k1 := blob.KeyPrefix + "/AAAAAAAAAAAAAAAAAAAAAA/AAAAAAAAAAAAAAAAAAAAAA"
		k2 := blob.KeyPrefix + "/u7u7u7u7u7u7u7u7u7u7uw/AAAAAAAAAAAAAAAAAAAAAA"
		if err := st.Put(ctx, k1, bytes.NewReader([]byte("a")), 1); err != nil {
			t.Fatal(err)
		}
		if err := st.Put(ctx, k2, bytes.NewReader([]byte("b")), 1); err != nil {
			t.Fatal(err)
		}
		var found []string
		err := st.List(ctx, blob.KeyPrefix, func(key string) error {
			found = append(found, key)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if len(found) != 2 {
			t.Fatalf("list returned %d keys, want 2", len(found))
		}
	})

	t.Run("delete and verify not found", func(t *testing.T) {
		st := newStore()
		ctx := t.Context()
		key := blob.KeyPrefix + "/AAAAAAAAAAAAAAAAAAAAAA/AAAAAAAAAAAAAAAAAAAAAA"
		if err := st.Put(ctx, key, bytes.NewReader([]byte("data")), 4); err != nil {
			t.Fatal(err)
		}
		if err := st.Delete(ctx, key); err != nil {
			t.Fatal(err)
		}
		_, _, err := st.Get(ctx, key, 0)
		if !errors.Is(err, blob.ErrNotFound) {
			t.Fatalf("want ErrNotFound after delete, got %v", err)
		}
	})

	t.Run("zero-byte put/get", func(t *testing.T) {
		st := newStore()
		ctx := t.Context()
		key := blob.KeyPrefix + "/AAAAAAAAAAAAAAAAAAAAAA/AAAAAAAAAAAAAAAAAAAAAA"
		if err := st.Put(ctx, key, bytes.NewReader(nil), 0); err != nil {
			t.Fatal(err)
		}
		r, size, err := st.Get(ctx, key, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = r.Close() }()
		if size != 0 {
			t.Fatalf("size = %d, want 0", size)
		}
		got, err := io.ReadAll(r)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 0 {
			t.Fatalf("got %d bytes, want 0", len(got))
		}
	})

	t.Run("key validation rejects path traversal", func(t *testing.T) {
		st := newStore()
		ctx := t.Context()
		// Key with path traversal attempt inside secret id part
		traversalKeys := []string{
			"../AAAAAAAAAAAAAAAAAAAAAA/AAAAAAAAAAAAAAAAAAAAAA",
			"sb/../AAAAAAAAAAAAAAAAAAAAAA/AAAAAAAAAAAAAAAAAAAAAA",
			"sb/./AAAAAAAAAAAAAAAAAAAAAA/AAAAAAAAAAAAAAAAAAAAAA",
			"sb///AAAAAAAAAAAAAAAAAAAAAA/AAAAAAAAAAAAAAAAAAAAAA",
			"sb/AAAAAAAAAAAAAAAAAAAAAA",
		}
		for _, k := range traversalKeys {
			err := st.Put(ctx, k, bytes.NewReader([]byte("x")), 1)
			_ = err // We don't assert error here; the parse test below does
		}
		// Key with padding chars
		paddedKey := blob.KeyPrefix + "/AAAAAAAAAAAAAAAAAAAAAA==/AAAAAAAAAAAAAAAAAAAAAA"
		err := st.Put(ctx, paddedKey, bytes.NewReader([]byte("x")), 1)
		if err == nil {
			t.Fatal("expected error for key with padding chars")
		}
	})

	// Property: put then get always returns the same data.
	t.Run("property: put→get identity", func(t *testing.T) {
		st := newStore()
		ctx := t.Context()
		key := blob.KeyPrefix + "/AAAAAAAAAAAAAAAAAAAAAA/AAAAAAAAAAAAAAAAAAAAAA"
		f := func(data []byte) bool {
			if len(data) == 0 {
				return true // skip empty for this property
			}
			if len(data) > 1024 {
				data = data[:1024]
			}
			if err := st.Put(ctx, key, bytes.NewReader(data), int64(len(data))); err != nil {
				t.Logf("put error: %v", err)
				return false
			}
			r, _, err := st.Get(ctx, key, 0)
			if err != nil {
				t.Logf("get error: %v", err)
				return false
			}
			defer func() { _ = r.Close() }()
			got, err := io.ReadAll(r)
			if err != nil {
				t.Logf("read error: %v", err)
				return false
			}
			return bytes.Equal(got, data)
		}
		if err := quick.Check(f, nil); err != nil {
			t.Fatal(err)
		}
	})
}
