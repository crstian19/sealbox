package fsblob

import (
	"fmt"
	"syscall"
)

// Capacity returns the total size in bytes of the filesystem under the root,
// so the server can tell at start that its stored-bytes cap does not fit. On a
// volume without a size of its own it is the size of the disk below it.
func (s *Store) Capacity() (uint64, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(s.root, &st); err != nil {
		return 0, fmt.Errorf("fsblob: statfs: %w", err)
	}
	return st.Blocks * uint64(st.Bsize), nil //nolint:gosec // a block size is positive
}
