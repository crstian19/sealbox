package secret

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/crstian19/sealbox/internal/ratelimit"
	"github.com/crstian19/sealbox/internal/store"
)

// A transfer holds its units (the claim of a file, one of the client's slots)
// for holdTTL and renews them every holdRenew while it runs. A replica that
// dies stops renewing, so what it held is free again within holdTTL; two
// renewals may fail before a live transfer loses its place.
const (
	holdTTL   = 30 * time.Second
	holdRenew = 10 * time.Second
)

// overLimit is a hold or a budget refused because the limit is reached.
type overLimit struct{ retryAfter time.Duration }

func (e overLimit) Error() string { return "over the limit" }

// heldUnit is one thing a transfer holds in the limiter while it runs.
type heldUnit struct {
	key    string
	holder string
	weight int64
	limit  int64
}

// holds is what one transfer holds. The zero limiter (tests only) holds
// nothing.
type holds struct {
	rl    ratelimit.Limiter
	units []heldUnit
}

// holderID names one transfer, so a renewal finds its own hold and a drop
// frees no one else's.
func holderID() string { return rand.Text() }

// add queues one unit. take makes it effective.
func (h *holds) add(key, holder string, weight, limit int64) {
	h.units = append(h.units, heldUnit{key: key, holder: holder, weight: weight, limit: limit})
}

// take acquires every unit, or renews the ones this transfer already holds. It
// returns overLimit when one is refused, and the limiter's error when it cannot
// tell, which a caller must treat as a backend fault.
func (h *holds) take(ctx context.Context) error {
	if h.rl == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, fileStoreTimeout)
	defer cancel()
	for _, u := range h.units {
		ok, retry, err := h.rl.Hold(ctx, u.key, u.holder, u.weight, u.limit, holdTTL)
		if err != nil {
			return fmt.Errorf("hold: %w", err)
		}
		if !ok {
			return overLimit{retryAfter: retry}
		}
	}
	return nil
}

// drop frees every unit. It runs on a detached context, because a client that
// left must free its place too; a drop that fails is repaired by holdTTL.
func (h *holds) drop(ctx context.Context) {
	if h.rl == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), fileStoreTimeout)
	defer cancel()
	for _, u := range h.units {
		_ = h.rl.Drop(ctx, u.key, u.holder)
	}
}

// declaredPerClient is how many full-size creations one client may have
// declared and not completed: two, so a second one, or the retry of a failed
// one, never waits. The hourly budget bounds what it declares over time; this
// bounds how much of the store it can occupy with files that never arrive.
const declaredPerClient = 2

// declaredHold is the key and the holder of one record's declared bytes.
func declaredHold(ctx context.Context, id store.ID) (key, holder string) {
	return ratelimit.ScopeKey(ratelimit.ScopeDeclared, ratelimit.IPKey(ipFromCtx(ctx))), ratelimit.IDKey(id)
}

// holdDeclared counts the declared bytes of a record with files, the room for
// its envelope included, against its client until
// they are uploaded and completed (§9). A running upload renews the hold and an
// idle declaration loses it after store.UploadIdleTTL, when its record dies
// too. An upload from another address counts against that one. It returns
// overLimit or the limiter's error, like holds.take.
func holdDeclared(ctx context.Context, rl ratelimit.Limiter, rlCfg RateLimitConfig, maxRecordBytes int64, id store.ID, declared uint64) error {
	if rl == nil || limitsExempt(ctx, rlCfg.RateLimitExempt) {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, fileStoreTimeout)
	defer cancel()
	key, holder := declaredHold(ctx, id)
	//nolint:gosec // declared is bounded by the config (int64-safe)
	ok, retry, err := rl.Hold(ctx, key, holder, int64(declared), declaredPerClient*maxRecordBytes, store.UploadIdleTTL)
	if err != nil {
		return fmt.Errorf("hold declared bytes: %w", err)
	}
	if !ok {
		return overLimit{retryAfter: retry}
	}
	return nil
}

// releaseDeclared frees the declared bytes of a completed record. A completion
// from another address leaves them to their deadline.
func releaseDeclared(ctx context.Context, rl ratelimit.Limiter, id store.ID) {
	if rl == nil {
		return
	}
	key, holder := declaredHold(ctx, id)
	_ = rl.Drop(ctx, key, holder)
}

// holdError maps a failed hold to the error of a JSON route.
func holdError(err error) error {
	var over overLimit
	if errors.As(err, &over) {
		return rateLimitError(over.retryAfter)
	}
	return storeError(countFault{err: err})
}

// writeHoldError answers a failed take: the uniform 429 when a limit is
// reached, the uniform 503 when the limiter could not tell.
func writeHoldError(w http.ResponseWriter, msg string, err error) {
	var over overLimit
	if errors.As(err, &over) {
		writeUniform429(w, over.retryAfter)
		return
	}
	writeFileStoreError(w, msg, err)
}

// everyRenewal calls renew every holdRenew until the returned stop is called.
// stop waits for a renewal in flight, so nothing is taken again after the
// caller drops it.
func everyRenewal(ctx context.Context, renew func(ctx context.Context)) (stop func()) {
	ctx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	wg.Go(func() {
		t := time.NewTicker(holdRenew)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				renew(ctx)
			}
		}
	})
	return func() {
		cancel()
		wg.Wait()
	}
}
