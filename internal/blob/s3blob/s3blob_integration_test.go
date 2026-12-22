//go:build integration

package s3blob_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"testing"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"

	"github.com/crstian19/sealbox/internal/blob"
	"github.com/crstian19/sealbox/internal/blob/blobtest"
	"github.com/crstian19/sealbox/internal/blob/s3blob"
	"github.com/crstian19/sealbox/internal/testctr"
)

// TestS3Conformance runs the shared blob conformance suite against a real S3
// server in a container. It is behind the integration build tag and fails (not
// skips) when CI is set and Docker is missing.
func TestS3Conformance(t *testing.T) {
	endpoint, bucket, cleanup := startS3(t)
	defer cleanup()

	st, err := s3blob.New(s3blob.Config{
		Endpoint:  endpoint,
		Bucket:    bucket,
		Region:    "us-east-1",
		AccessKey: testAccessKey,
		SecretKey: testSecretKey,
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
	endpoint, bucket, cleanup := startS3(t)
	defer cleanup()

	st, err := s3blob.New(s3blob.Config{
		Endpoint:  endpoint,
		Bucket:    bucket,
		Region:    "us-east-1",
		AccessKey: testAccessKey,
		SecretKey: testSecretKey,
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
	endpoint, bucket, cleanup := startS3(t)
	defer cleanup()

	st, err := s3blob.New(s3blob.Config{
		Endpoint:  endpoint,
		Bucket:    bucket,
		Region:    "us-east-1",
		AccessKey: testAccessKey,
		SecretKey: testSecretKey,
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
	endpoint, bucket, cleanup := startS3(t)
	defer cleanup()

	st, err := s3blob.New(s3blob.Config{
		Endpoint:  endpoint,
		Bucket:    bucket,
		Region:    "us-east-1",
		AccessKey: testAccessKey,
		SecretKey: testSecretKey,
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
		AccessKey: testAccessKey,
		SecretKey: testSecretKey,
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

// s3Image is a small S3 gateway that keeps the objects in a directory. The
// backend talks plain S3, so any server that speaks it can stand here.
const s3Image = "ghcr.io/versity/versitygw:v1.12.0@sha256:6c597c8e9f7aa4ea25ebc1c414349949d1b385a08eac84705e1ec2a876bb8158"

// The credentials of the throwaway server.
const (
	testAccessKey = "sealbox-test"
	testSecretKey = "sealbox-test-secret" //nolint:gosec // G101: a throwaway container on this machine
)

// startS3 starts an S3 server and returns its endpoint, a bucket and a cleanup
// function. It skips the test when Docker is unavailable and fails when CI is
// set, since the suite must not pass without its server.
func startS3(t *testing.T) (endpoint, bucket string, cleanup func()) {
	t.Helper()
	ctx := t.Context()

	const port = "7070/tcp"
	testctr.Pull(ctx, t, s3Image)

	ctr, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: testcontainers.ContainerRequest{
			Image: s3Image,
			Cmd:   []string{"posix", "/tmp"},
			Env: map[string]string{
				"ROOT_ACCESS_KEY": testAccessKey,
				"ROOT_SECRET_KEY": testSecretKey,
			},
			ExposedPorts: []string{port},
			WaitingFor:   wait.ForListeningPort(port),
		},
		Started: true,
	})
	if err != nil {
		if os.Getenv("CI") != "" {
			t.Fatalf("start the S3 server in CI: %v", err)
		}
		t.Skipf("Docker not available: %v", err)
	}
	cleanup = func() { _ = ctr.Terminate(context.WithoutCancel(ctx)) }

	endpoint, err = ctr.PortEndpoint(ctx, port, "")
	if err != nil {
		cleanup()
		t.Fatal(err)
	}

	bucket = "sealbox-test"
	cli, err := minio.New(endpoint, &minio.Options{
		Creds: credentials.NewStaticV4(testAccessKey, testSecretKey, ""),
	})
	if err != nil {
		cleanup()
		t.Fatal(err)
	}
	if err := cli.MakeBucket(ctx, bucket, minio.MakeBucketOptions{Region: "us-east-1"}); err != nil {
		cleanup()
		t.Fatal(err)
	}

	return endpoint, bucket, cleanup
}
