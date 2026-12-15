// Package s3blob implements the blob.Store interface on S3-compatible object
// storage (§6.2 of the protocol spec). Keys are object names under the configured
// bucket with the "sb/<secret-id-b64u>/<file-id-b64u>" shape.
package s3blob

// Package s3blob implements the blob.Store interface on S3-compatible object
// storage (§6.2 of the protocol spec). Keys are object names under the configured
// bucket with the "sb/<secret-id-b64u>/<file-id-b64u>" shape.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"

	"github.com/crstian19/sealbox/internal/blob"
)

// partSize is what one upload above it buffers in memory: the smallest part S3
// accepts, not the client's default of 16 MiB, because the server streams many
// uploads at a time. Ten thousand parts of it still hold 48 GiB.
const partSize = 5 << 20

// Config holds the S3 connection parameters (§6.2). Never log keys or
// credentials.
type Config struct {
	Endpoint  string
	Bucket    string
	Region    string
	AccessKey string
	SecretKey string
	UseSSL    bool
}

// Store is the S3 blob backend (§6.2). Keys are object names under the
// configured bucket with the "sb/<secret-id-b64u>/<file-id-b64u>" shape.
type Store struct {
	client *minio.Client
	bucket string
}

// New creates a Store from cfg. The S3 client connects lazily; a real
// connection attempt happens on the first Put/Get/Delete/List call.
func New(cfg Config) (*Store, error) {
	creds := credentials.NewStaticV4(cfg.AccessKey, cfg.SecretKey, "")
	cli, err := minio.New(cfg.Endpoint, &minio.Options{
		Creds:  creds,
		Secure: cfg.UseSSL,
		Region: cfg.Region,
	})
	if err != nil {
		return nil, fmt.Errorf("s3blob: %w", err)
	}
	return &Store{client: cli, bucket: cfg.Bucket}, nil
}

// Put stores the contents of r under key as exactly size bytes. It streams
// with PutObject and wraps the reader in an exact-length reader: the reader
// returns io.EOF exactly at the declared size and io.ErrUnexpectedEOF when
// the source ends early. A size mismatch (short source or extra bytes) is
// ErrSizeMismatch and nothing is stored; S3 and network faults surface
// through s3Err, never as a size mismatch.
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

	limited := &exactReader{Reader: r, remaining: size}
	_, err := s.client.PutObject(ctx, s.bucket, key, limited, size, minio.PutObjectOptions{PartSize: partSize})
	if err != nil {
		// A short source surfaces as ErrUnexpectedEOF from the exactReader;
		// everything else is an S3 or network fault, never a size mismatch.
		if errors.Is(err, io.ErrUnexpectedEOF) {
			return blob.ErrSizeMismatch
		}
		// Chainguard MinIO closes the connection when the stream is short,
		// wrapping the error in a *url.Error with the text
		// "Connection closed by foreign host". The server may have
		// stored partial data before closing, so delete the object.
		var ue *url.Error
		if errors.As(err, &ue) && strings.Contains(ue.Err.Error(), "Connection closed by foreign host") {
			_ = s.client.RemoveObject(ctx, s.bucket, key, minio.RemoveObjectOptions{})
			return blob.ErrSizeMismatch
		}
		return s3Err(ctx, err)
	}

	// The upload succeeded: check for extra bytes after the declared size.
	// One extra byte means the stream did not match the declared size; the
	// stored object is deleted so nothing partial remains.
	var probe [1]byte
	n, perr := r.Read(probe[:])
	if n > 0 || (perr == nil && n == 0) {
		_ = s.client.RemoveObject(ctx, s.bucket, key, minio.RemoveObjectOptions{})
		return blob.ErrSizeMismatch
	}
	return nil
}

// Get returns a reader over the value stored under key, starting at offset.
// It stat's first to get the size, then get's with the Range header.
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

	// Stat the object to get its total size.
	info, err := s.client.StatObject(ctx, s.bucket, key, minio.StatObjectOptions{})
	if err != nil {
		return nil, 0, s3Err(ctx, err)
	}
	if offset > info.Size {
		return nil, 0, blob.ErrInvalid
	}

	// Get the object with a range: bytes=offset-
	opts := minio.GetObjectOptions{}
	if offset > 0 {
		if err := opts.SetRange(offset, 0); err != nil {
			return nil, 0, blob.ErrInvalid
		}
	}
	obj, err := s.client.GetObject(ctx, s.bucket, key, opts)
	if err != nil {
		return nil, 0, s3Err(ctx, err)
	}
	return obj, info.Size, nil
}

// Delete removes the object under key. S3 RemoveObject is idempotent: a
// missing object returns no error.
func (s *Store) Delete(ctx context.Context, key string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, err := blob.ParseKey(key); err != nil {
		return err
	}
	return s.client.RemoveObject(ctx, s.bucket, key, minio.RemoveObjectOptions{})
}

// List calls fn for every key under prefix. If prefix is empty, every key
// is listed. Keys are listed in lexical order (default V2 listing).
func (s *Store) List(ctx context.Context, prefix string, fn func(key string) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	opts := minio.ListObjectsOptions{
		Recursive: true,
		Prefix:    prefix,
	}
	for obj := range s.client.ListObjects(ctx, s.bucket, opts) {
		if obj.Err != nil {
			return fmt.Errorf("s3blob: list object: %w", obj.Err)
		}
		if err := fn(obj.Key); err != nil {
			return err
		}
	}
	return nil
}

// s3Err maps a minio error to the sentinel errors of the blob package.
func s3Err(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err == nil {
		return nil
	}
	errResp := minio.ToErrorResponse(err)
	if errResp.Code == "NoSuchKey" {
		return blob.ErrNotFound
	}
	if errResp.Code == "InvalidRange" {
		return blob.ErrInvalid
	}
	return fmt.Errorf("s3blob: %w", err)
}

// exactReader wraps an io.Reader and limits it to exactly n bytes: Read
// returns io.EOF exactly at the limit and io.ErrUnexpectedEOF when the
// source ends before the limit. Network faults from the underlying reader
// pass through untouched, so callers never mistake them for a size mismatch.
type exactReader struct {
	io.Reader
	remaining int64
}

func (r *exactReader) Read(p []byte) (int, error) {
	if r.remaining <= 0 {
		return 0, io.EOF
	}
	if int64(len(p)) > r.remaining {
		p = p[:r.remaining]
	}
	n, err := r.Reader.Read(p)
	r.remaining -= int64(n)
	if errors.Is(err, io.EOF) && r.remaining > 0 {
		return n, io.ErrUnexpectedEOF
	}
	return n, err
}

// Ensure Store implements blob.Store.
var _ blob.Store = (*Store)(nil)
