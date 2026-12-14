package janitor

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/crstian19/sealbox/internal/blob"
)

// blockingBlob is a blob.Store whose List blocks until its context ends, the
// way a slow listing does during an orderly shutdown.
type blockingBlob struct {
	started chan struct{}
}

func (b *blockingBlob) Put(context.Context, string, io.Reader, int64) error { return nil }

func (b *blockingBlob) Get(context.Context, string, int64) (io.ReadCloser, int64, error) {
	return nil, 0, blob.ErrNotFound
}

func (b *blockingBlob) Delete(context.Context, string) error { return nil }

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
}
