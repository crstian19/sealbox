package secret

// The failed-read counters of §9: a guess that cannot be counted is
// a backend fault, not a plain miss, and a client that leaves right after its
// wrong guess still counts against the limit.

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/crstian19/sealbox/internal/ratelimit"
	"github.com/crstian19/sealbox/internal/store"
)

// hitFaultLimiter counts and peeks like MemLimiter and fails only on Hit, like
// a limiter that went away between the peek and the store call.
type hitFaultLimiter struct {
	*ratelimit.MemLimiter
	err error
}

func (l *hitFaultLimiter) Hit(context.Context, string, time.Duration) error { return l.err }

// ctxLimiter is MemLimiter behind the Valkey rule that a call on a context that
// is already done fails instead of counting (valkeylimit checks ctx.Err first).
// Only the two methods the read path uses are overridden.
type ctxLimiter struct{ *ratelimit.MemLimiter }

func (l *ctxLimiter) Peek(ctx context.Context, key string, limit int, window time.Duration) (bool, time.Duration, error) {
	if err := ctx.Err(); err != nil {
		return false, 0, err
	}
	return l.MemLimiter.Peek(ctx, key, limit, window)
}

func (l *ctxLimiter) Hit(ctx context.Context, key string, window time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return l.MemLimiter.Hit(ctx, key, window)
}

// readFaultStore fails Read with a plain error, like a store whose backend went
// away, so a test can capture the uniform 503 of a down store on that route.
type readFaultStore struct {
	store.Store
	err error
}

func (s *readFaultStore) Read(context.Context, store.ID, []byte) (store.ReadResult, error) {
	return store.ReadResult{}, s.err
}

// requestReadFaultStore fails RequestKey the same way for the request flow.
type requestReadFaultStore struct {
	store.RequestStore
	err error
}

func (s *requestReadFaultStore) RequestKey(context.Context, store.ID, []byte) ([]byte, error) {
	return nil, s.err
}

// disconnectStore cancels the request context once the store has answered the
// guess, like a client that leaves right after a failed read.
type disconnectStore struct {
	store.Store
	cancel context.CancelFunc
}

func (s *disconnectStore) Read(ctx context.Context, id store.ID, tok []byte) (store.ReadResult, error) {
	res, err := s.Store.Read(ctx, id, tok)
	s.cancel()
	return res, err
}

// TestFailedReadCountFaultIs503 checks that a failed read whose counter cannot
// be written answers the store's 503 and not the uniform 404: an uncounted
// guess must not look like a plain miss. Only the not-found branch
// reaches this 503, so it still says nothing about whether the id exists.
func TestFailedReadCountFaultIs503(t *testing.T) {
	clk := quotaClock()
	id := encode(randomID())
	auth := map[string]string{"Authorization": "Sealbox " + encode(make([]byte, store.TokenSize))}
	rlCfg := RateLimitConfig{FailedReadsPerMinute: 5, FailedReadsPerIDPerMinute: 50}

	// The body a down store answers on the same two routes.
	down := bothFlowsServer(
		&readFaultStore{Store: store.NewMemory(clk), err: errors.New("disk on fire")},
		&requestReadFaultStore{RequestStore: store.NewRequestMemory(clk), err: errors.New("disk on fire")},
		nil, rlCfg,
	)
	faulty := bothFlowsServer(store.NewMemory(clk), store.NewRequestMemory(clk),
		&hitFaultLimiter{MemLimiter: ratelimit.NewMemLimiter(clk, 0), err: errors.New("connection refused")}, rlCfg)

	tests := []struct {
		name   string
		method string
		path   string
	}{
		{"secret read", http.MethodPost, "/api/secrets/" + id + "/read"},
		{"request key", http.MethodGet, "/api/requests/" + id},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			want := doFrom(down, "198.51.100.70", tt.method, tt.path, "", auth)
			if want.Code != http.StatusServiceUnavailable {
				t.Fatalf("down store: %d, want 503; body %s", want.Code, want.Body.String())
			}
			rec := doFrom(faulty, "198.51.100.71", tt.method, tt.path, "", auth)
			if rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("uncounted guess: %d, want 503; body %s", rec.Code, rec.Body.String())
			}
			if rec.Body.String() != want.Body.String() {
				t.Fatalf("uncounted guess: body %s, want the store-fault body %s", rec.Body.String(), want.Body.String())
			}
			if ra := rec.Header().Get("Retry-After"); ra != "" {
				t.Fatalf("uncounted guess: Retry-After %q, only a 429 carries one", ra)
			}
		})
	}
}

// TestFailedReadCountedAfterClientLeaves checks that a wrong guess is counted
// even when the client disconnects while the store answers, so leaving early
// is not a way to guess without filling the counter (§9). The per-id ceiling is
// peeked after that count on the same detached context, so the answer is still
// the uniform 404 and never the "client gone" 400 a cancelled request maps to.
func TestFailedReadCountedAfterClientLeaves(t *testing.T) {
	clk := quotaClock()
	ctx, cancel := context.WithCancel(context.Background())
	h := bothFlowsServer(
		&disconnectStore{Store: store.NewMemory(clk), cancel: cancel},
		nil,
		&ctxLimiter{MemLimiter: ratelimit.NewMemLimiter(clk, 0)},
		RateLimitConfig{FailedReadsPerMinute: 1, FailedReadsPerIDPerMinute: 10},
	)
	path := "/api/secrets/" + encode(randomID()) + "/read"
	auth := map[string]string{"Authorization": "Sealbox " + encode(make([]byte, store.TokenSize))}

	rec := doFromCtx(ctx, h, "198.51.100.80", http.MethodPost, path, "", auth)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("wrong read while the client left: %d, want the uniform 404; body %s", rec.Code, rec.Body.String())
	}
	// The guess counted, so the next one from the same client is limited.
	assert429(t, doFrom(h, "198.51.100.80", http.MethodPost, path, "", auth))
}
