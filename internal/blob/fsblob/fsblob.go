// Package fsblob implements the blob.Store interface on a local filesystem
// (§6.2 of the protocol spec): files under a root directory, keys
// "sb/<secret-id-b64u>/<file-id-b64u>". Writes go to a temp file in the same
// directory, fsync, then rename; permissions 0600/0700.
package fsblob

// Package fsblob implements the blob.Store interface on a local filesystem
// (§6.2 of the protocol spec): files under a root directory, keys
// "sb/<secret-id-b64u>/<file-id-b64u>". Writes go to a temp file in the same
// directory, fsync, then rename; permissions 0600/0700.

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/crstian19/sealbox/internal/blob"
)

// Store is the filesystem blob backend (§6.2): files under a root directory,
// keys "sb/<secret-id-b64u>/<file-id-b64u>". Writes go to a temp file in the
// same directory, fsync, then rename; permissions 0600/0700.
type Store struct {
	root string
	mu   sync.Mutex // guards concurrent puts/deletes on the same root
}

// New returns a fsblob.Store rooted at dir. The directory must exist.
func New(dir string) *Store {
	return &Store{root: dir}
}

// Put stores the contents of r under key as exactly size bytes. It writes to a
// temp file in the same directory, fsyncs, then renames atomically. A size
// mismatch is ErrSizeMismatch and nothing is stored.
func (s *Store) Put(ctx context.Context, key string, r io.Reader, size int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, err := blob.ParseKey(key); err != nil {
		return err
	}
	if size < 0 {
		return blob.ErrInvalid
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	// Write to a temp file in the same directory so rename is atomic.
	tmp, err := os.CreateTemp(s.root, ".blob-tmp-*")
	if err != nil {
		return fmt.Errorf("fsblob: temp file: %w", err)
	}
	tmpName := tmp.Name()
	defer func() {
		if tmpName != "" {
			_ = os.Remove(tmpName)
		}
	}()

	// Stream the reader to the temp file, enforcing exact size.
	written, err := io.Copy(tmp, io.LimitReader(r, size+1))
	if err != nil {
		_ = tmp.Close()
		return fmt.Errorf("fsblob: copy: %w", err)
	}
	if written != size {
		_ = tmp.Close()
		return blob.ErrSizeMismatch
	}

	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("fsblob: fsync: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("fsblob: close temp: %w", err)
	}

	// Target path inside the root directory.
	target := s.target(key)
	if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
		return fmt.Errorf("fsblob: mkdir: %w", err)
	}
	if err := os.Chmod(target, 0600); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("fsblob: chmod: %w", err)
	}
	if err := os.Rename(tmpName, target); err != nil {
		return fmt.Errorf("fsblob: rename: %w", err)
	}
	tmpName = "" // prevent cleanup after successful rename
	return nil
}

// Get returns a reader over the value stored under key, starting at offset.
func (s *Store) Get(ctx context.Context, key string, offset int64) (io.ReadCloser, int64, error) {
	if err := ctx.Err(); err != nil {
		return nil, 0, err
	}
	if _, err := blob.ParseKey(key); err != nil {
		return nil, 0, err
	}
	if offset < 0 {
		return nil, 0, blob.ErrInvalid
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	fi, err := os.Stat(s.target(key))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, 0, blob.ErrNotFound
		}
		return nil, 0, fmt.Errorf("fsblob: stat: %w", err)
	}
	if offset > fi.Size() {
		return nil, 0, blob.ErrInvalid
	}

	f, err := os.Open(s.target(key))
	if err != nil {
		return nil, 0, fmt.Errorf("fsblob: open: %w", err)
	}
	if offset > 0 {
		if _, err := f.Seek(offset, io.SeekStart); err != nil {
			_ = f.Close()
			return nil, 0, fmt.Errorf("fsblob: seek: %w", err)
		}
	}
	return f, fi.Size(), nil
}

// Delete removes the value stored under key. Deleting a missing key is not an
// error.
func (s *Store) Delete(ctx context.Context, key string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, err := blob.ParseKey(key); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	err := os.Remove(s.target(key))
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("fsblob: remove: %w", err)
	}
	return nil
}

// List calls fn for every key under prefix, in lexical order.
func (s *Store) List(ctx context.Context, prefix string, fn func(key string) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	var keys []string
	err := filepath.WalkDir(s.root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(s.root, path)
		if err != nil {
			return err
		}
		key := filepath.ToSlash(rel)
		if prefix != "" && !strings.HasPrefix(key, prefix) {
			return nil
		}
		keys = append(keys, key)
		return nil
	})
	if err != nil {
		return fmt.Errorf("fsblob: walk: %w", err)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if err := fn(k); err != nil {
			return err
		}
	}
	return nil
}

// target maps a key to its file path inside the root directory.
func (s *Store) target(key string) string {
	return filepath.Join(s.root, filepath.FromSlash(key))
}

// Ensure fsblob implements blob.Store.
var _ blob.Store = (*Store)(nil)
