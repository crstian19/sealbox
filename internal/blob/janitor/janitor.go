// Package janitor runs a periodic sweep of the blob store (§6.2), deleting
// blobs whose secret record is gone and has no live tombstone.
package janitor

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/crstian19/sealbox/internal/blob"
	"github.com/crstian19/sealbox/internal/store"
)

// TempSweeper is a blob backend that writes through a temp file next to the
// target and renames it into place. The filesystem backend implements it; a
// backend without local files does not.
type TempSweeper interface {
	// RemoveStaleTemp deletes temp files an upload left behind when it died
	// before its rename. The backend owns the age, so a file still being
	// written is never touched.
	RemoveStaleTemp() error
}

// RequestChecker reports whether a request-a-secret id still needs its blobs
// (§4.3). The request store implements it; the janitor keeps a request blob
// while the request exists in any state or while its response grants live,
// unless the blob belongs to a response reservation that lapsed.
type RequestChecker interface {
	// ExistsRequest reports whether the request has a live record.
	ExistsRequest(ctx context.Context, id store.ID) (bool, error)
	// HasRequestTombstone reports whether the request has a live tombstone.
	HasRequestTombstone(ctx context.Context, id store.ID) (bool, error)
	// AbandonedResponseFile reports whether the file id was declared by a
	// response reservation that lapsed, its grace window has passed and the
	// blob is therefore collectable.
	AbandonedResponseFile(ctx context.Context, id store.ID, fileID []byte) (bool, error)
}

// Janitor sweeps the blob store periodically, deleting orphaned blobs.
// A blob is orphaned if its secret record is gone, there is no live
// tombstone and either its request has no live record and no live tombstone
// or the blob belongs to a response reservation that lapsed (§6.2). Blobs of
// live records are kept.
type Janitor struct {
	blobStore blob.Store
	store     store.Store
	requests  RequestChecker
	interval  time.Duration
	logger    *slog.Logger
	quit      chan struct{}
	wg        sync.WaitGroup
}

// New creates a Janitor that sweeps every interval. Both flows share the blob
// key shape "sb/<id>/<file-id>", so a sweep asks requests before it deletes a
// blob whose secret it does not know (§4.3); without that check request blobs
// would be deleted as orphans. Interval 0 disables the sweep: Start returns
// without a goroutine and Stop is a no-op.
func New(blobStore blob.Store, store store.Store, requests RequestChecker, interval time.Duration, logger *slog.Logger) *Janitor {
	return &Janitor{
		blobStore: blobStore,
		store:     store,
		requests:  requests,
		interval:  interval,
		logger:    logger,
		quit:      make(chan struct{}),
	}
}

// Start begins the periodic sweep. If interval is 0 the janitor is disabled
// (New does not set a default), so Start and Stop are no-ops.
func (j *Janitor) Start() {
	if j.interval == 0 {
		return
	}
	j.wg.Add(1)
	go j.run()
}

// Stop signals the sweeper to stop. If Start was a no-op it returns immediately.
func (j *Janitor) Stop() {
	if j.interval == 0 {
		return
	}
	close(j.quit)
	j.wg.Wait()
}

func (j *Janitor) run() {
	defer j.wg.Done()
	ticker := time.NewTicker(j.interval)
	defer ticker.Stop()
	for {
		select {
		case <-j.quit:
			return
		case <-ticker.C:
			j.sweep()
		}
	}
}

// sweep runs one sweep with the timeout the periodic runner uses.
func (j *Janitor) sweep() {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	j.Sweep(ctx)
}

// Sweep lists all blob keys under the "sb/" prefix once and deletes the ones
// that are orphaned. It sweeps stale temp files first, so a crash mid-upload
// does not leak them (§6.2). It logs only counts and error types, never blob
// keys (which carry secret ids). The ticker calls it; a test or an
// administrative task can call it directly.
func (j *Janitor) Sweep(ctx context.Context) {
	j.logger.Info("blob janitor: starting sweep")
	j.reclaimBytes(ctx)
	j.removeStaleTemp()

	var keys []string
	if err := j.blobStore.List(ctx, blob.KeyPrefix+"/", func(key string) error {
		keys = append(keys, key)
		return nil
	}); err != nil {
		j.logger.Error("blob janitor: list failed", "error_type", fmt.Sprintf("%T", err))
		return
	}

	deleted := 0
	kept := 0
	for _, key := range keys {
		if j.shouldDelete(ctx, key) {
			if err := j.blobStore.Delete(ctx, key); err != nil {
				j.logger.Error("blob janitor: delete failed", "error_type", fmt.Sprintf("%T", err))
			} else {
				deleted++
			}
		} else {
			kept++
		}
	}
	j.logger.Info("blob janitor: sweep done", "deleted", deleted, "kept", kept)
}

// reclaimBytes frees the declared bytes of records whose deadline passed while
// no operation touched them (§9). A record's bytes are freed once, when the
// record dies (burn, last read, expiry, lapsed response reservation), so
// deleting the blobs of a record that is already gone never decrements a
// second time; this sweep only makes the count current on a quiet instance.
// Both backends also reclaim the due entries inside the reservation that
// checks the cap, so the account is correct at every decision even without a
// sweep.
func (j *Janitor) reclaimBytes(ctx context.Context) {
	for _, src := range []any{j.store, j.requests} {
		reclaimer, ok := src.(store.Reclaimer)
		if !ok {
			continue
		}
		if err := reclaimer.ReclaimExpired(ctx); err != nil {
			j.logger.Error("blob janitor: reclaim expired stored bytes failed", "error_type", fmt.Sprintf("%T", err))
		}
	}
}

// removeStaleTemp deletes temp files a crashed upload left behind, when the
// backend keeps them (§6.2). It runs before the list so the sweep never sees
// a temp file as a blob.
func (j *Janitor) removeStaleTemp() {
	sweeper, ok := j.blobStore.(TempSweeper)
	if !ok {
		return
	}
	if err := sweeper.RemoveStaleTemp(); err != nil {
		j.logger.Error("blob janitor: stale temp sweep failed", "error_type", fmt.Sprintf("%T", err))
	}
}

// shouldDelete returns true if the secret for key has no record and no
// tombstone, meaning the blob is orphaned.
func (j *Janitor) shouldDelete(ctx context.Context, key string) bool {
	// Try to parse the key. Keys that don't match the expected shape
	// are silently ignored (they may be from a different system).
	k, err := blob.ParseKey(key)
	if err != nil {
		// Not our key shape, keep it.
		return false
	}
	id := k.SecretID()

	hasRec, err := j.store.Exists(ctx, id)
	if err != nil {
		// If we can't check, keep the blob to avoid data loss.
		return false
	}
	if hasRec {
		return false
	}
	hasTombstone, err := j.store.HasTombstone(ctx, id)
	if err != nil {
		return false
	}
	if hasTombstone {
		return false
	}
	// The id may belong to a request instead of a secret (§4.3).
	return j.requestBlobCollectable(ctx, id, k.FileID())
}

// requestBlobCollectable reports whether a blob whose secret record and
// tombstone are both gone can be deleted because its request no longer needs
// it (§4.3, §6.2). A request blob stays while the request has a live record
// or a live tombstone, and the only blobs a live record may drop are those of
// a response reservation that lapsed and whose grace window has passed: a
// live claim, a completed response and a download grant all keep their blobs.
// Anything the checker cannot tell is kept.
func (j *Janitor) requestBlobCollectable(ctx context.Context, id store.ID, fileID store.ID) bool {
	alive, err := j.requests.ExistsRequest(ctx, id)
	if err != nil {
		return false
	}
	if !alive {
		granted, err := j.requests.HasRequestTombstone(ctx, id)
		if err != nil {
			return false
		}
		return !granted
	}
	abandoned, err := j.requests.AbandonedResponseFile(ctx, id, fileID)
	if err != nil {
		return false
	}
	return abandoned
}
