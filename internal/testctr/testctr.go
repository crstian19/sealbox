// Package testctr pulls the images that the integration tests run in
// containers, so a failing pull is reported as a failing pull.
package testctr

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"testing"
	"time"

	"github.com/moby/moby/api/pkg/authconfig"
	"github.com/moby/moby/client"
	"github.com/testcontainers/testcontainers-go"
)

const (
	// attempts is how many times Pull tries before it gives up.
	attempts = 6
	// wait is the pause before the second attempt; it doubles with each retry.
	wait = 5 * time.Second
)

// Pull makes sure the daemon holds image before the test starts a container on
// it. An image already in the store is left alone; one that is missing is
// pulled, retried and checked, and a pull that cannot happen fails the test.
//
// It is needed because testcontainers-go decides on its own whether to pull,
// and the pull it then does drains the response without reading it. The daemon
// reports a failure that happens after the first progress message inside a 200
// body, not as an HTTP error, so that failure looks like a success and the
// container start then fails with "No such image", which says nothing about the
// registry, the network or the reason. A reference pinned by digest has no tag
// to fall back to, so it never recovers on its own.
//
// Pulling here reads the stream (see pullError), then checks that the image
// really reached the store. That turns the silent failure into a retry and, if
// the attempts run out, into the reason the daemon gave.
//
// The waits between attempts are bounded on purpose: six attempts with the
// pause doubling from 5s spend about 2.5 minutes waiting. That rides out a
// registry that refuses for a short while (a rate limit or a brief outage ends
// on its own, in minutes) without stalling a job that cannot succeed until its
// timeout.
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

	return pull(ctx, image, dockerRepo{provider: provider, logf: t.Logf}, wait, t.Logf)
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
	// logf reports what the pull does not fail on, like a pull without
	// credentials for the registry.
	logf func(string, ...any)
}

func (r dockerRepo) pull(ctx context.Context, image string) error {
	// A daemon pull authenticates with the credential the client sends in the
	// request and nothing else: a login only writes the docker config, which the
	// daemon never reads for a pull. Without this header a private registry
	// answers unauthorized however the daemon is logged in.
	registry, auth, err := registryAuth(ctx, image)
	if err != nil {
		// A registry the config has no entry for is pulled anonymously, which is
		// what a public image needs. Only the registry goes to the log: the error
		// can carry what the credential helper said, and a helper holds tokens.
		r.logf("pull %s: no credentials for %s, pulling anonymously", image, registry)
	}

	stream, err := r.provider.Client().ImagePull(ctx, image, client.ImagePullOptions{RegistryAuth: auth})
	if err != nil {
		// The request failed before any progress: no daemon, no auth, a 5xx.
		return err
	}
	defer func() {
		_ = stream.Close()
	}()

	return pullError(stream)
}

func (r dockerRepo) has(ctx context.Context, image string) error {
	_, err := r.provider.Client().ImageInspect(ctx, image)
	return err
}

// registryAuth returns the registry a pull of image goes to and the credential
// the daemon needs for it, encoded for the X-Registry-Auth header.
//
// The credential is read from the docker config, the file `docker login` writes
// and the one testcontainers-go reads for its own pulls, through its helper for
// exactly this. An encoded value that is empty means an anonymous pull: the
// config has no entry for the registry, and a public registry needs none.
func registryAuth(ctx context.Context, image string) (registry, encoded string, err error) {
	registry, auth, err := testcontainers.DockerImageAuth(ctx, image)
	if err != nil {
		return registry, "", fmt.Errorf("look up the credential for %s: %w", registry, err)
	}

	encoded, err = authconfig.Encode(auth)
	if err != nil {
		return registry, "", fmt.Errorf("encode the credential: %w", err)
	}

	return registry, encoded, nil
}

// pullMessage is the part of a daemon pull message that reports a failure. The
// daemon sends the reason as an error string next to the progress lines, and
// repeats it in an errorDetail object, then ends the stream as if all had gone
// well: a reader that only copies the body to its end sees no error at all.
type pullMessage struct {
	Error       string `json:"error"`
	ErrorDetail struct {
		Message string `json:"message"`
	} `json:"errorDetail"`
}

// pullError reads a pull stream to its end and returns the failure the daemon
// reported in it, if any. A stream that ends cleanly with no error message
// means the pull worked; a stream that breaks is a pull that did not finish.
func pullError(stream io.Reader) error {
	dec := json.NewDecoder(stream)

	for {
		var msg pullMessage

		err := dec.Decode(&msg)
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if msg.Error != "" {
			return errors.New(msg.Error)
		}
		if msg.ErrorDetail.Message != "" {
			return errors.New(msg.ErrorDetail.Message)
		}
	}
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
			case <-time.After(pause << (attempt - 2)):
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
