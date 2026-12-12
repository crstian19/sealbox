package testctr

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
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
