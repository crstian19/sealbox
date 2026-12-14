//go:build integration

package s3blob_test

import (
	"bytes"
	"errors"
	"io"
	"os"
	"testing"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
	tcminio "github.com/testcontainers/testcontainers-go/modules/minio"

	"github.com/crstian19/sealbox/internal/blob"
	"github.com/crstian19/sealbox/internal/blob/blobtest"
	"github.com/crstian19/sealbox/internal/blob/s3blob"
	"github.com/crstian19/sealbox/internal/testctr"
)

// TestS3Conformance runs the shared blob conformance suite against a real
// MinIO container. It is behind the integration build tag and fails (not
// skips) when CI is set and Docker is missing.
func TestS3Conformance(t *testing.T) {
	endpoint, bucket, cleanup := startMinIO(t)
	defer cleanup()

	st, err := s3blob.New(s3blob.Config{
		Endpoint:  endpoint,
		Bucket:    bucket,
		Region:    "us-east-1",
		AccessKey: "minioadmin",
		SecretKey: "minioadmin",
		UseSSL:    false,
	})
	if err != nil {
		t.Fatal(err)
	}

	blobtest.Run(t, func() blob.Store { return st })
}

// TestS3ExactSizeMismatch verifies that a short stream returns
// ErrSizeMismatch and stores nothing.
func TestS3ExactSizeMismatch(t *testing.T) {
	ctx := t.Context()
	endpoint, bucket, cleanup := startMinIO(t)
	defer cleanup()

	st, err := s3blob.New(s3blob.Config{
		Endpoint:  endpoint,
		Bucket:    bucket,
		Region:    "us-east-1",
		AccessKey: "minioadmin",
		SecretKey: "minioadmin",
		UseSSL:    false,
	})
	if err != nil {
		t.Fatal(err)
	}

	key := blob.KeyPrefix + "/AAAAAAAAAAAAAAAAAAAAAA/AAAAAAAAAAAAAAAAAAAAAA"
	err = st.Put(ctx, key, bytes.NewReader([]byte("short")), 100)
	if !errors.Is(err, blob.ErrSizeMismatch) {
		t.Fatalf("want ErrSizeMismatch, got %v", err)
	}
	_, _, err = st.Get(ctx, key, 0)
	if !errors.Is(err, blob.ErrNotFound) {
		t.Fatalf("blob stored after size mismatch: %v", err)
	}
}

// TestS3ExtraBytesRejected verifies that extra bytes after the declared size
// return ErrSizeMismatch and delete the stored object.
func TestS3ExtraBytesRejected(t *testing.T) {
	ctx := t.Context()
	endpoint, bucket, cleanup := startMinIO(t)
	defer cleanup()

	st, err := s3blob.New(s3blob.Config{
		Endpoint:  endpoint,
		Bucket:    bucket,
		Region:    "us-east-1",
		AccessKey: "minioadmin",
		SecretKey: "minioadmin",
		UseSSL:    false,
	})
	if err != nil {
		t.Fatal(err)
	}

	key := blob.KeyPrefix + "/AAAAAAAAAAAAAAAAAAAAAA/AAAAAAAAAAAAAAAAAAAAAA"
	// Declare 5 bytes but send 10.
	err = st.Put(ctx, key, bytes.NewReader([]byte("hello world")), 5)
	if !errors.Is(err, blob.ErrSizeMismatch) {
		t.Fatalf("want ErrSizeMismatch, got %v", err)
	}
	_, _, err = st.Get(ctx, key, 0)
	if !errors.Is(err, blob.ErrNotFound) {
		t.Fatalf("blob stored after extra bytes: %v", err)
	}
}

// TestS3PutGetRoundTrip is a focused test for the S3 backend.
func TestS3PutGetRoundTrip(t *testing.T) {
	ctx := t.Context()
	endpoint, bucket, cleanup := startMinIO(t)
	defer cleanup()

	st, err := s3blob.New(s3blob.Config{
		Endpoint:  endpoint,
		Bucket:    bucket,
		Region:    "us-east-1",
		AccessKey: "minioadmin",
		SecretKey: "minioadmin",
		UseSSL:    false,
	})
	if err != nil {
		t.Fatal(err)
	}

	key := blob.KeyPrefix + "/AAAAAAAAAAAAAAAAAAAAAA/AAAAAAAAAAAAAAAAAAAAAA"
	data := []byte("hello s3 blob")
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
}

// TestS3NetworkErrorNotSizeMismatch verifies that a network error during Put
// is not reported as ErrSizeMismatch.
func TestS3NetworkErrorNotSizeMismatch(t *testing.T) {
	// Use a bogus endpoint so the connection fails.
	st, err := s3blob.New(s3blob.Config{
		Endpoint:  "127.0.0.1:1",
		Bucket:    "nope",
		Region:    "us-east-1",
		AccessKey: "minioadmin",
		SecretKey: "minioadmin",
		UseSSL:    false,
	})
	if err != nil {
		t.Fatal(err)
	}

	key := blob.KeyPrefix + "/AAAAAAAAAAAAAAAAAAAAAA/AAAAAAAAAAAAAAAAAAAAAA"
	err = st.Put(t.Context(), key, bytes.NewReader([]byte("data")), 4)
	if errors.Is(err, blob.ErrSizeMismatch) {
		t.Fatalf("network error reported as size mismatch: %v", err)
	}
	if err == nil {
		t.Fatal("expected error, got nil")
	}
}

// startMinIO starts a MinIO container and returns the endpoint, bucket name
// and a cleanup function. It fails (not skips) when CI is set and Docker is
// missing; otherwise it skips with a message.
func startMinIO(t *testing.T) (endpoint, bucket string, cleanup func()) {
	t.Helper()
	ctx := t.Context()

	if os.Getenv("CI") == "true" {
		// In CI, Docker must be available; fail hard if it is not.
		if _, err := os.Stat("/var/run/docker.sock"); err != nil {
			t.Fatal("CI=true but Docker is not available")
		}
	}

	// The image is pinned by digest, so nothing can stand in for it: pull it
	// first and let a failed pull report itself instead of a missing image.
	image := testctr.Mirror("cgr.dev/chainguard/minio@sha256:3afa53f93cbc0f3301d3d0fb455a66462b0195f0010d587c2f589dcec0a6627e")
	testctr.Pull(ctx, t, image)

	ctr, err := tcminio.Run(ctx, image)
	if err != nil {
		if os.Getenv("CI") == "true" {
			t.Fatalf("start MinIO in CI: %v", err)
		}
		t.Skipf("MinIO not available: %v", err)
	}

	connStr, err := ctr.ConnectionString(ctx)
	if err != nil {
		t.Fatal(err)
	}
	endpoint = connStr

	// Create a bucket.
	bucket = "sealbox-test"
	mcli, err := minio.New(endpoint, &minio.Options{
		Creds:  credentials.NewStaticV4("minioadmin", "minioadmin", ""),
		Secure: false,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := mcli.MakeBucket(ctx, bucket, minio.MakeBucketOptions{}); err != nil {
		t.Fatal(err)
	}

	return endpoint, bucket, func() {
		_ = ctr.Terminate(ctx)
	}
}
