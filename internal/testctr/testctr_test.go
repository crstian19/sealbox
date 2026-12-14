package testctr

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/api/pkg/authconfig"
)

// noWait keeps the retries instant in the tests.
const noWait = 0

var errMissing = errors.New("daemon: no such image")

// fakeRepo records the calls and answers them from the given queues. A queue
// that runs out repeats its last answer.
type fakeRepo struct {
	pulls    []error
	hasImage []error
	pulled   int
	checked  int
}

func (r *fakeRepo) pull(context.Context, string) error {
	r.pulled++
	return next(r.pulls, r.pulled)
}

func (r *fakeRepo) has(context.Context, string) error {
	r.checked++
	return next(r.hasImage, r.checked)
}

func next(queue []error, call int) error {
	if len(queue) == 0 {
		return nil
	}
	if call > len(queue) {
		return queue[len(queue)-1]
	}
	return queue[call-1]
}

func TestPull(t *testing.T) {
	scenarios := []struct {
		name string
		// pulls and has answer the daemon calls in order; the first has call
		// is the check before any pull.
		pulls []error
		has   []error
		// wantErr is the reason the pull gives up, empty when it succeeds.
		wantErr error
		// wantPulls and wantChecks are the calls the daemon should see, and
		// wantLogs the failures the user gets told about.
		wantPulls  int
		wantChecks int
		wantLogs   int
	}{
		{
			name: "an image already in the store is not pulled again",
			// Tests run many times on the same daemon, and a pull would need
			// the registry even when the image is right there.
			wantPulls:  0,
			wantChecks: 1,
			wantLogs:   0,
		},
		{
			name: "a pull that reports success but leaves the store empty is retried",
			// The library drops the daemon's error body, so the pull looks
			// fine while nothing was registered.
			has:        []error{errMissing, errMissing, nil},
			wantPulls:  2,
			wantChecks: 3,
			wantLogs:   1,
		},
		{
			name:       "a pull that fails is retried",
			pulls:      []error{errors.New("connection reset by peer"), nil},
			has:        []error{errMissing, nil},
			wantPulls:  2,
			wantChecks: 2,
			wantLogs:   1,
		},
		{
			name:       "the pull error is returned once the attempts run out",
			pulls:      []error{errors.New("manifest unknown")},
			has:        []error{errMissing},
			wantErr:    errors.New("manifest unknown"),
			wantPulls:  attempts,
			wantChecks: 1,
			wantLogs:   attempts,
		},
		{
			name:       "the store error is returned when every pull leaves it empty",
			has:        []error{errMissing},
			wantErr:    errMissing,
			wantPulls:  attempts,
			wantChecks: attempts + 1,
			wantLogs:   attempts,
		},
	}

	for _, s := range scenarios {
		t.Run(s.name, func(t *testing.T) {
			fake := &fakeRepo{pulls: s.pulls, hasImage: s.has}
			var logged []string
			logf := func(format string, args ...any) {
				logged = append(logged, format)
				_ = args
			}

			err := pull(t.Context(), "registry.example/image@sha256:00", fake, noWait, logf)

			if s.wantErr == nil && err != nil {
				t.Fatalf("pull: %v, want nil", err)
			}
			if s.wantErr != nil {
				if err == nil {
					t.Fatalf("pull: nil, want %v", s.wantErr)
				}
				if !strings.Contains(err.Error(), s.wantErr.Error()) {
					t.Fatalf("pull: %v, want %v", err, s.wantErr)
				}
			}
			if fake.pulled != s.wantPulls {
				t.Errorf("pulls: %d, want %d", fake.pulled, s.wantPulls)
			}
			if fake.checked != s.wantChecks {
				t.Errorf("store checks: %d, want %d", fake.checked, s.wantChecks)
			}
			if len(logged) != s.wantLogs {
				t.Errorf("logged failures: %d, want %d", len(logged), s.wantLogs)
			}
		})
	}
}

func TestPullError(t *testing.T) {
	const rateLimited = "toomanyrequests: You have reached your pull rate limit"

	scenarios := []struct {
		name string
		// stream is what the daemon sends inside the 200 body.
		stream string
		// wantErr is the failure pull should report, empty when the stream
		// reports none.
		wantErr string
	}{
		{
			name:   "a clean stream is a pull that worked",
			stream: `{"status":"Pulling from chainguard/minio"}` + `{"status":"Digest: sha256:3afa"}` + `{"status":"Status: Downloaded newer image"}`,
		},
		{
			name:   "an empty stream is a pull that worked",
			stream: "",
		},
		{
			// The daemon reports the failure mid-stream and ends the body as if
			// nothing had happened: this is the message that was lost.
			name:    "an error between progress lines is returned",
			stream:  `{"status":"Pulling from chainguard/minio"}{"errorDetail":{"message":"` + rateLimited + `"},"error":"` + rateLimited + `"}{"status":"Status: Image is up to date"}`,
			wantErr: rateLimited,
		},
		{
			name:    "an errorDetail without the error string is returned",
			stream:  `{"status":"Pulling from chainguard/minio"}{"errorDetail":{"message":"manifest unknown"}}`,
			wantErr: "manifest unknown",
		},
		{
			name:    "the stream error is not hidden by a later progress line",
			stream:  `{"error":"manifest unknown"}{"status":"Downloading"}`,
			wantErr: "manifest unknown",
		},
	}

	for _, s := range scenarios {
		t.Run(s.name, func(t *testing.T) {
			err := pullError(strings.NewReader(s.stream))

			if s.wantErr == "" {
				if err != nil {
					t.Fatalf("pullError: %v, want nil", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("pullError: nil, want %v", s.wantErr)
			}
			if !strings.Contains(err.Error(), s.wantErr) {
				t.Fatalf("pullError: %v, want %v", err, s.wantErr)
			}
		})
	}
}

func TestPullErrorReportsATruncatedStream(t *testing.T) {
	// A body that stops mid-message is a pull that did not finish either, and
	// the decoding error is the only thing left to report.
	err := pullError(strings.NewReader(`{"status":"Pulling"}{"errorDetail":{"mess`))
	if err == nil {
		t.Fatal("pullError: nil, want a decoding error")
	}
	if errors.Is(err, io.EOF) {
		t.Fatalf("pullError: %v, want anything but a clean end of stream", err)
	}
}

func TestPullStopsWhenTheContextEnds(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	fake := &fakeRepo{pulls: []error{errors.New("timeout")}, hasImage: []error{errMissing}}
	if err := pull(ctx, "registry.example/image@sha256:00", fake, time.Millisecond, t.Logf); !errors.Is(err, context.Canceled) {
		t.Fatalf("pull: %v, want %v", err, context.Canceled)
	}
	if fake.pulled != 1 {
		t.Fatalf("pulls: %d, want 1", fake.pulled)
	}
}

func TestRegistryAuth(t *testing.T) {
	const (
		image = "ghcr.io/crstian19/sealbox/test-images/valkey@sha256:27dd9c06d1b21ee6043699c635a9a2ce8f0d17d32c826190f9fdfcab83bf8508"
		user  = "github-actions"
		token = "ghs_exampletoken"
		// basic is base64 of user:token, the shape `docker login` stores.
		basic = "Z2l0aHViLWFjdGlvbnM6Z2hzX2V4YW1wbGV0b2tlbg=="
	)

	scenarios := []struct {
		name string
		// file is the docker config the pull reads the credential from, the
		// file `docker login` writes.
		file string
		// wantAuth says whether the pull carries a credential, wantErr whether
		// reading the config is expected to report one. Either way the pull
		// still happens: without a credential it is anonymous.
		wantAuth bool
		wantErr  bool
	}{
		{
			// What `docker login` writes, and what the daemon never reads.
			name:     "the entry of the registry is sent",
			file:     `{"auths":{"ghcr.io":{"auth":"` + basic + `"}}}`,
			wantAuth: true,
		},
		{
			name:     "an entry with a username and a password is sent",
			file:     `{"auths":{"ghcr.io":{"username":"` + user + `","password":"` + token + `"}}}`,
			wantAuth: true,
		},
		{
			// A public registry, and the docker.io case: no entry, no login.
			name:    "a config with no entry for the registry is anonymous",
			file:    `{"auths":{}}`,
			wantErr: true,
		},
		{
			name:    "a config that cannot be read is anonymous",
			file:    `{"auths":`,
			wantErr: true,
		},
	}

	for _, s := range scenarios {
		t.Run(s.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(s.file), 0o600); err != nil {
				t.Fatalf("write docker config: %v", err)
			}
			t.Setenv("DOCKER_CONFIG", dir)

			registry, encoded, err := registryAuth(t.Context(), image)

			if registry != "ghcr.io" {
				t.Fatalf("registry: %q, want %q", registry, "ghcr.io")
			}
			if s.wantErr != (err != nil) {
				t.Fatalf("registryAuth: %v, want error %t", err, s.wantErr)
			}
			if !s.wantAuth {
				if encoded != "" {
					t.Fatalf("encoded auth: %q, want empty", encoded)
				}
				return
			}
			if err != nil {
				t.Fatalf("registryAuth: %v, want nil", err)
			}

			// The daemon expects base64url of the auth JSON: decoding it is
			// what proves the pull would authenticate.
			auth, err := authconfig.Decode(encoded)
			if err != nil {
				t.Fatalf("decode auth: %v", err)
			}
			if auth.Username != user || auth.Password != token {
				t.Fatalf("credential: %q/%q, want %q/%q", auth.Username, auth.Password, user, token)
			}
		})
	}
}
