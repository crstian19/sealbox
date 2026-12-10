// Package fsblob implements the blob.Store interface on a local filesystem
// (§6.2 of the protocol spec): files under a root directory, keys
// "sb/<secret-id-b64u>/<file-id-b64u>". Writes go to a temp file in the
// target's own directory, fsync, then rename; rename is atomic per key, so
// no lock serialises Put/Get across keys. Permissions 0600/0700.
package fsblob

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/crstian19/sealbox/internal/blob"
)

// TempFileAge is how long a temp file may sit before RemoveStaleTemp deletes
// it: an upload that never finished within this window is dead weight. A
// running upload keeps writing, which refreshes the file's mtime, so this age
// only ever catches a dead one.
const TempFileAge = time.Hour

// Store is the filesystem blob backend (§6.2): files under a root directory,
// keys "sb/<secret-id-b64u>/<file-id-b64u>". Writes go to a temp file in the
// target's own directory, fsync, then rename.
type Store struct {
	root string
}

// New returns a fsblob.Store rooted at dir. The directory must exist.
func New(dir string) *Store {
	return &Store{root: dir}
}

// Put stores the contents of r under key as exactly size bytes. It writes to
// a temp file in the target's directory, fsyncs the file, renames atomically
// and fsyncs the directory, so a crash never leaves a half-written blob. A
// size mismatch is ErrSizeMismatch and nothing is stored. Concurrent Puts of
// different keys never block each other.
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

	// Write to a temp file in the target's directory so rename is atomic.
	// The directory may not exist yet: create it before the temp file.
	target := s.target(key)
	dir := filepath.Dir(target)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return fmt.Errorf("fsblob: mkdir: %w", err)
	}

	tmp, err := os.CreateTemp(dir, ".blob-tmp-*")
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
	// 0600 from CreateTemp; os.Rename keeps the inode's mode, so no Chmod.

	if err := os.Rename(tmpName, target); err != nil {
		return fmt.Errorf("fsblob: rename: %w", err)
	}
	tmpName = "" // prevent cleanup after successful rename

	// fsync the directory so the rename survives a crash.
	d, err := os.Open(dir) //nolint:gosec // dir is from filepath.Dir of validated blob key path
	if err != nil {
		return fmt.Errorf("fsblob: open dir: %w", err)
	}
	if err := d.Sync(); err != nil {
		_ = d.Close()
		return fmt.Errorf("fsblob: fsync dir: %w", err)
	}
	return d.Close()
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
// error. Empty "sb/<secret-id>" directories left behind are removed too, so
// the root never accumulates empty directories.
func (s *Store) Delete(ctx context.Context, key string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, err := blob.ParseKey(key); err != nil {
		return err
	}
	err := os.Remove(s.target(key))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("fsblob: remove: %w", err)
	}
	// Remove the parent directory if it is now empty. "directory not empty"
	// means another file lives there, which is fine.
	dir := filepath.Dir(s.target(key))
	if base := filepath.Dir(dir); dir != base {
		if err := os.Remove(dir); err != nil && !errors.Is(err, os.ErrNotExist) && !errors.Is(err, syscall.ENOTEMPTY) {
			return fmt.Errorf("fsblob: rmdir: %w", err)
		}
	}
	return nil
}

// RemoveStaleTemp deletes temp files (".blob-tmp-*") older than TempFileAge.
// The janitor calls it so an upload that died mid-stream does not leave
// garbage behind forever.
func (s *Store) RemoveStaleTemp() error {
	cutoff := time.Now().Add(-TempFileAge)
	var firstErr error
	err := filepath.WalkDir(s.root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if !strings.HasPrefix(d.Name(), ".blob-tmp-") {
			return nil
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		if fi.ModTime().Before(cutoff) {
			if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) { //nolint:gosec // path is within s.root, validated by WalkDir
				if firstErr == nil {
					firstErr = fmt.Errorf("fsblob: remove stale temp: %w", err)
				}
			}
		}
		return nil
	})
	if err != nil && firstErr == nil {
		return fmt.Errorf("fsblob: walk for stale temp: %w", err)
	}
	return firstErr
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
