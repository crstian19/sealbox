package janitor

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/crstian19/sealbox/internal/blob"
	"github.com/crstian19/sealbox/internal/store"
)

// blockingBlob is a blob.Store whose List blocks until its context ends, the
// way a slow listing does during an orderly shutdown. A TempSweeper that never
// runs proves the sweep stopped before the temp-file step.
type blockingBlob struct {
	started chan struct{}
	stale   int
}

func (b *blockingBlob) Put(context.Context, string, io.Reader, int64) error { return nil }

func (b *blockingBlob) Get(context.Context, string, int64) (io.ReadCloser, int64, error) {
	return nil, 0, blob.ErrNotFound
}

func (b *blockingBlob) Delete(context.Context, string) error { return nil }

// RemoveStaleTemp implements TempSweeper and counts its calls.
func (b *blockingBlob) RemoveStaleTemp() error { b.stale++; return nil }

func (b *blockingBlob) List(ctx context.Context, _ string, _ func(key string) error) error {
	// The sweep loop may start one more listing after the interruption, so
	// signal the first one only.
	select {
	case <-b.started:
	default:
		close(b.started)
	}
	<-ctx.Done()
	return ctx.Err()
}

// TestStopCancelsSweepInFlight pins the shutdown order of the janitor: Stop
// cancels a sweep that is still listing, so it ends with the process instead
// of running to its three-minute timeout against a client the shutdown closes
// right after. The interrupted sweep logs that it was interrupted, not a
// store fault at ERROR level, and a second Stop is a no-op (the shutdown path
// stops it explicitly and defers one stop too).
func TestStopCancelsSweepInFlight(t *testing.T) {
	var logs strings.Builder
	logger := slog.New(slog.NewTextHandler(&logs, nil))
	bs := &blockingBlob{started: make(chan struct{})}
	j := New(bs, &fakeStore{liveIDs: map[string]bool{}}, &fakeRequests{}, 10*time.Millisecond, logger)
	j.Start()

	select {
	case <-bs.started:
	case <-time.After(5 * time.Second):
		t.Fatal("the sweep never started")
	}

	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		j.Stop()
	}()
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("Stop waited for the sweep in flight instead of cancelling it")
	}

	// The deferred Stop of the shutdown path runs after the explicit one.
	j.Stop()

	if got := logs.String(); strings.Contains(got, "list failed") {
		t.Errorf("a shutdown logged a store fault: %s", got)
	} else if !strings.Contains(got, "sweep interrupted") {
		t.Errorf("the interrupted sweep logged no reason: %s", got)
	}
	if bs.stale == 0 {
		t.Error("the sweep before the interruption ran no stale temp sweep")
	}
}

// blockingReclaimer is a store.Reclaimer whose ReclaimExpired blocks until
// its context ends, the way a slow Valkey call does when the shutdown cancels
// the janitor mid-reclaim. Both store sources block on it.
type blockingReclaimer struct {
	started chan struct{}
}

// ReclaimExpired implements store.Reclaimer.
func (r *blockingReclaimer) ReclaimExpired(ctx context.Context) error {
	select {
	case <-r.started:
	default:
		close(r.started)
	}
	<-ctx.Done()
	return ctx.Err()
}

// TestStopCancelsSweepInReclaim pins the shutdown of the reclaim step: Stop
// cancels the sweep while ReclaimExpired is talking to the store, the call
// returns context.Canceled, and the sweep must read that as an interruption,
// not log a store fault at ERROR. The listing and the stale temp sweep never
// run after the cancellation.
func TestStopCancelsSweepInReclaim(t *testing.T) {
	var logs strings.Builder
	logger := slog.New(slog.NewTextHandler(&logs, nil))
	bs := &blockingBlob{started: make(chan struct{})}
	rec := &blockingReclaimer{started: make(chan struct{})}
	st := &cancelReclaimStore{fakeStore: fakeStore{liveIDs: map[string]bool{}}, rec: rec}
	rq := &cancelReclaimRequests{fakeRequests: fakeRequests{liveIDs: map[string]bool{}}, rec: rec}
	j := New(bs, st, rq, 10*time.Millisecond, logger)
	j.Start()

	select {
	case <-rec.started:
	case <-time.After(5 * time.Second):
		t.Fatal("the sweep never reached the reclaim step")
	}

	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		j.Stop()
	}()
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("Stop waited for the sweep in flight instead of cancelling it")
	}

	got := logs.String()
	if strings.Contains(got, "reclaim expired stored bytes failed") {
		t.Errorf("a shutdown logged a reclaim fault: %s", got)
	}
	if strings.Contains(got, "ERROR") {
		t.Errorf("a cancelled sweep logged at ERROR level: %s", got)
	}
	if !strings.Contains(got, "sweep interrupted") {
		t.Errorf("the interrupted sweep logged no reason: %s", got)
	}
	if bs.stale != 0 {
		t.Errorf("the cancelled sweep ran the stale temp sweep %d times, want 0", bs.stale)
	}
}

// cancelReclaimStore is a fakeStore whose ReclaimExpired delegates to an
// injected Reclaimer.
type cancelReclaimStore struct {
	fakeStore
	rec store.Reclaimer
}

// ReclaimExpired implements store.Reclaimer.
func (s *cancelReclaimStore) ReclaimExpired(ctx context.Context) error {
	return s.rec.ReclaimExpired(ctx)
}

// cancelReclaimRequests is a fakeRequests whose ReclaimExpired delegates to
// an injected Reclaimer.
type cancelReclaimRequests struct {
	fakeRequests
	rec store.Reclaimer
}

// ReclaimExpired implements store.Reclaimer.
func (s *cancelReclaimRequests) ReclaimExpired(ctx context.Context) error {
	return s.rec.ReclaimExpired(ctx)
}
