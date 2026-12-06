// Package blob stores the encrypted file blobs of declared files (§6.2 of
// the protocol spec). The interface has two backends: a filesystem backend
// (fsblob) for development and tests, and an S3-compatible backend
// (s3blob) for production. The janitor sweeps blobs whose secret record is
// gone and has no live tombstone.
//
// Error discipline: every failure a caller can trigger (missing key,
// malformed key, size mismatch) returns the sentinel errors of this package,
// never backend-specific errors, so callers cannot tell the failure kinds
// apart beyond what the spec allows (uniform 404 / 400).
package blob

import (
	"context"
	"errors"
	"io"
)

// Sentinel errors returned by every backend.
var (
	// ErrNotFound marks a key that does not exist. Callers map it to the
	// uniform 404 (§5): a missing blob reveals nothing.
	ErrNotFound = errors.New("blob: not found")

	// ErrInvalid marks malformed input: a key of the wrong shape or a
	// declared size out of range.
	ErrInvalid = errors.New("blob: invalid input")

	// ErrTooLarge marks a size above the configured maximum.
	ErrTooLarge = errors.New("blob: size too large")

	// ErrSizeMismatch marks a stream whose actual byte count differs from
	// the declared size: fewer or more bytes than declared → error, and
	// nothing is stored (§6.2 exact-size rule).
	ErrSizeMismatch = errors.New("blob: size does not match the declared size")

	// ErrClosed marks a reader returned by Get after the caller closed it.
	ErrClosed = errors.New("blob: reader closed")
)

// KeyPrefix is the fixed prefix of every blob key (§6.2).
const KeyPrefix = "sb"

// Store is the blob storage contract (§6.2). One backend implements it for
// every secret; the conformance suite in internal/blob/blobtest checks the
// semantics. Keys are always of the shape
// "sb/<secret-id-b64u>/<file-id-b64u>", where both ids are base64url (no
// padding) of 16 bytes. Backends must reject any other key: no path
// traversal, no absolute paths, no separators inside parts.
type Store interface {
	// Put stores the contents of r under key as exactly size bytes.
	// size must be >= 0. A stream whose actual byte count differs from
	// size is ErrSizeMismatch and nothing is stored. Implementations write
	// atomically: a failed upload never replaces the previous value nor
	// leaves a partial object behind.
	Put(ctx context.Context, key string, r io.Reader, size int64) error

	// Get returns a reader over the value stored under key, starting at
	// offset bytes into it, and the total stored size. offset 0 returns the
	// whole value. A missing key returns ErrNotFound; an offset beyond the
	// stored size returns ErrInvalid.
	Get(ctx context.Context, key string, offset int64) (io.ReadCloser, int64, error)

	// Delete removes the value stored under key. Deleting a missing key is
	// not an error (idempotent), so the janitor never races a burn.
	Delete(ctx context.Context, key string) error

	// List calls fn for every key under prefix, in lexical order. Returning
	// an error from fn stops the sweep. An empty prefix lists every key.
	List(ctx context.Context, prefix string, fn func(key string) error) error
}
