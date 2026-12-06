package blobtest

import (
	"bytes"
	"testing"

	"github.com/crstian19/sealbox/internal/blob"
	"github.com/crstian19/sealbox/internal/blob/fsblob"
)

// TestFS passes the conformance suite against the fs backend.
func TestFS(t *testing.T) {
	Run(t, func() blob.Store {
		return fsblob.New(t.TempDir())
	})
}

// TestPathTraversal ensures fsblob rejects any key that is not exactly
// "sb/<b64u 16B>/<b64u 16B>".
func TestPathTraversal(t *testing.T) {
	dir := t.TempDir()
	st := fsblob.New(dir)
	ctx := t.Context()

	traversalKeys := []string{
		"../secret/file",
		"sb/../secret/file",
		"/absolute/path",
		"sb//double/slash",
		"sb/has/slash/here",
		"",
		"sb/",
		"sb/a/b/c",
		"sb/AAAAAAAAAAAAAAAAAAAAAA/AAAAAAAAAAAAAAAAAAAAAA/u7u7u7u7u7u7u7u7u7u7uw/CCCC",
	}
	for _, k := range traversalKeys {
		err := st.Put(ctx, k, bytes.NewReader([]byte("x")), 1)
		if err == nil {
			t.Errorf("Put accepted traversal key %q", k)
		}
		_, _, err = st.Get(ctx, k, 0)
		if err == nil {
			t.Errorf("Get accepted traversal key %q", k)
		}
	}
}
