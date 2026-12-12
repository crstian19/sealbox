// Package testctr pulls the images that the integration tests run in
// containers, so a failing pull is reported as a failing pull.
package testctr

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/testcontainers/testcontainers-go"
)

const (
	// attempts is how many times Pull tries before it gives up.
	attempts = 3
	// wait is the pause before the second attempt; it grows with each retry.
	wait = time.Second
)

// Pull makes sure the daemon holds image before the test starts a container on
// it. An image already in the store is left alone; one that is missing is
// pulled, retried and checked, and a pull that cannot happen fails the test.
//
// It is needed because testcontainers-go decides on its own whether to pull:
// one image inspect, and a pull only when the inspect says the image is
// missing. That pull drains the response without reading it, but the daemon
// reports a failure that happens after the first progress message inside a 200
// body, not as an HTTP error. The failure therefore looks like a success, and
// the container start then fails with "No such image", which says nothing
// about the registry, the network or the reason. A reference pinned by digest
// has no tag to fall back to, so it never recovers on its own.
//
// Pulling here, then checking that the image really reached the store, turns
// that into a retry and, if the attempts run out, into the error of the pull.
//
// A pull that cannot happen fails the test when CI is set, since the
// integration suite must not pass without its containers, and skips it
// otherwise, like the container starts do themselves.
func Pull(ctx context.Context, t *testing.T, image string) {
	t.Helper()

	err := pullImage(ctx, t, image)
	if err == nil {
		return
	}
	if os.Getenv("CI") != "" {
		t.Fatalf("pull %s: %v", image, err)
	}
	t.Skipf("docker not available: %v", err)
}

// pullImage pulls image into the daemon the container starts will use.
func pullImage(ctx context.Context, t *testing.T, image string) error {
	t.Helper()

	provider, err := testcontainers.NewDockerProvider()
	if err != nil {
		return err
	}
	defer func() {
		if err := provider.Close(); err != nil {
			t.Logf("close docker provider: %v", err)
		}
	}()

	return pull(ctx, image, dockerRepo{provider: provider}, wait, t.Logf)
}

// repo is the part of the daemon pull needs: fetch an image, and tell whether
// the store has it.
type repo interface {
	pull(ctx context.Context, image string) error
	has(ctx context.Context, image string) error
}

// dockerRepo is the daemon behind a test provider.
type dockerRepo struct {
	provider *testcontainers.DockerProvider
}

func (r dockerRepo) pull(ctx context.Context, image string) error {
	return r.provider.PullImage(ctx, image)
}

func (r dockerRepo) has(ctx context.Context, image string) error {
	_, err := r.provider.Client().ImageInspect(ctx, image)
	return err
}

// pull pulls image until the store has it, or the attempts run out. An image
// already in the store is left alone: it needs no network. A pull that reports
// no error but leaves the image out of the store counts as a failed attempt:
// that is the shape testcontainers-go gets wrong.
func pull(ctx context.Context, image string, images repo, pause time.Duration, logf func(string, ...any)) error {
	if err := images.has(ctx, image); err == nil {
		return nil
	}

	var err error

	for attempt := 1; attempt <= attempts; attempt++ {
		if attempt > 1 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(pause * time.Duration(attempt-1)):
			}
		}

		if err = images.pull(ctx, image); err != nil {
			logf("pull %s: attempt %d of %d: %v", image, attempt, attempts, err)
			continue
		}

		if err = images.has(ctx, image); err == nil {
			return nil
		}
		logf("pull %s: attempt %d of %d: pulled but not in the store: %v", image, attempt, attempts, err)
	}

	return err
}
