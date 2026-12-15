package secret

// The raw file routes answer 404 only when the store said not found. A backend
// fault, or a store that does not answer, is the uniform 503 (§5): a
// recipient who already spent the view must not read an outage as "gone".

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/synctest"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/crstian19/sealbox/internal/blob/fsblob"
	"github.com/crstian19/sealbox/internal/ratelimit"
	"github.com/crstian19/sealbox/internal/store"
)

// checkFault answers every check the file routes make with answer.
type checkFault struct {
	store.Store
	store.RequestStore
	answer func(ctx context.Context) error
}

func (f *checkFault) ReclaimExpired(context.Context) error { return nil }

func (f *checkFault) AdminBurn(context.Context, store.ID) error { return nil }

func (f *checkFault) PendingUpload(ctx context.Context, _ store.ID, _, _ []byte) (store.PendingUpload, error) {
	return store.PendingUpload{}, f.answer(ctx)
}

func (f *checkFault) PendingResponseUpload(ctx context.Context, _ store.ID, _, _ []byte) (store.PendingUpload, error) {
	return store.PendingUpload{}, f.answer(ctx)
}

func (f *checkFault) FileGrant(ctx context.Context, _ store.ID, _, _ []byte) error {
	return f.answer(ctx)
}

func (f *checkFault) RequestFileGrant(ctx context.Context, _ store.ID, _, _ []byte) error {
	return f.answer(ctx)
}

func TestFileRoutesAnswerStoreFaults(t *testing.T) {
	file := "/files/" + encode(bytes.Repeat([]byte{0x11}, store.IDSize))
	id := encode(bytes.Repeat([]byte{0x22}, store.IDSize))
	routes := []struct{ name, method, path string }{
		{"secret upload", http.MethodPut, "/secrets/" + id + file},
		{"secret download", http.MethodGet, "/secrets/" + id + file},
		{"response upload", http.MethodPut, "/requests/" + id + "/response" + file},
		{"response download", http.MethodGet, "/requests/" + id + "/response" + file},
	}
	answers := []struct {
		name   string
		answer func(ctx context.Context) error
		status int
		body   string
	}{
		{
			"not found", func(context.Context) error { return store.ErrNotFound },
			http.StatusNotFound, `{"title":"Not Found","status":404,"detail":"Not Found"}` + "\n",
		},
		{
			"backend down", func(context.Context) error { return errors.New("connection refused") },
			http.StatusServiceUnavailable, `{"title":"Service Unavailable","status":503,"detail":"Service Unavailable"}` + "\n",
		},
		{
			// The store client keeps retrying a dead connection until its
			// context ends, so only a deadline of ours ends the wait.
			"backend hangs", func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() },
			http.StatusServiceUnavailable, `{"title":"Service Unavailable","status":503,"detail":"Service Unavailable"}` + "\n",
		},
	}
	for _, rt := range routes {
		for _, a := range answers {
			t.Run(rt.name+"/"+a.name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					st := &checkFault{answer: a.answer}
					r := chi.NewRouter()
					bs := fsblob.New(t.TempDir())
					MountFileRoutes(r, st, bs, fileConfig(), nil, RateLimitConfig{})
					MountRequestFileRoutes(r, st, bs, RequestConfig{}, nil, RateLimitConfig{})

					// A client that waits a minute: the answer must come long before.
					ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
					defer cancel()
					req := httptest.NewRequestWithContext(ctx, rt.method, rt.path, nil)
					req.Header.Set("Authorization", "Sealbox "+encode(make([]byte, store.TokenSize)))
					rec := httptest.NewRecorder()
					start := time.Now()
					r.ServeHTTP(rec, req)
					if took := time.Since(start); took > 10*time.Second {
						t.Fatalf("answered after %s, want at most 10s", took)
					}
					if rec.Code != a.status || rec.Body.String() != a.body {
						t.Fatalf("answer = %d %q, want %d %q", rec.Code, rec.Body.String(), a.status, a.body)
					}
				})
			})
		}
	}
}

// hangingLimiter never answers a count, like a store that stopped replying.
type hangingLimiter struct{ *ratelimit.MemLimiter }

func (hangingLimiter) AllowRead(ctx context.Context, _ string, _ int, _ time.Duration) (bool, time.Duration, error) {
	<-ctx.Done()
	return false, 0, ctx.Err()
}

// TestCallsLimitAnswersAnOutage: the calls limit runs ahead of the routes, so
// without a deadline of its own it holds the request theirs would have ended.
func TestCallsLimitAnswersAnOutage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		h := LimitCalls(hangingLimiter{}, RateLimitConfig{CallsPerMinute: 300})(http.NotFoundHandler())
		rec := httptest.NewRecorder()
		start := time.Now()
		h.ServeHTTP(rec, httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/secrets/x/files/y", nil))
		if took := time.Since(start); rec.Code != http.StatusServiceUnavailable || rec.Body.String() != uniform503 || took > fileStoreTimeout {
			t.Fatalf("outage: %d %q after %s", rec.Code, rec.Body, took)
		}
	})
}
