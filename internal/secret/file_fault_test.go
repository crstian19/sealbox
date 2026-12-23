package secret

// The raw file routes answer 404 only when the store said not found. A backend
// fault, or a store that does not answer, is the uniform 503 (§5): a
// recipient who already spent the view must not read an outage as "gone".

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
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

// leaveLimiter makes the request context end while it waits for an answer,
// like a client that disconnected during a backend outage.
type leaveLimiter struct {
	*ratelimit.MemLimiter
	leave func()
}

func (l leaveLimiter) AllowRead(ctx context.Context, _ string, _ int, _ time.Duration) (bool, time.Duration, error) {
	l.leave()
	<-ctx.Done()
	return false, 0, ctx.Err()
}

// captureDefaultLogs sends the global logger into a buffer and restores the
// previous default when the test ends.
func captureDefaultLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var logs bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return &logs
}

// errorEntries parses the buffered JSON log lines and returns the ERROR ones.
func errorEntries(t *testing.T, logs string) []map[string]any {
	t.Helper()
	var entries []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(logs), "\n") {
		if line == "" {
			continue
		}
		var entry map[string]any
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatalf("log line is not JSON: %q: %v", line, err)
		}
		if entry["level"] == "ERROR" {
			entries = append(entries, entry)
		}
	}
	return entries
}

// TestCallsLimitLogsItsOwnTimeoutOnce checks that a backend that hangs behind
// the calls limit logs one error line when the deadline is ours, and none when
// the client left first.
func TestCallsLimitLogsItsOwnTimeoutOnce(t *testing.T) {
	t.Run("our timeout", func(t *testing.T) {
		logs := captureDefaultLogs(t)
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
			defer cancel()
			h := LimitCalls(hangingLimiter{}, RateLimitConfig{CallsPerMinute: 300})(http.NotFoundHandler())
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/secrets/x/files/y", nil))
			if rec.Code != http.StatusServiceUnavailable || rec.Body.String() != uniform503 {
				t.Fatalf("outage: %d %q, want 503 %q", rec.Code, rec.Body.String(), uniform503)
			}
		})
		entries := errorEntries(t, logs.String())
		if len(entries) != 1 {
			t.Fatalf("error lines = %d, want 1:\n%s", len(entries), logs.String())
		}
	})

	t.Run("client left", func(t *testing.T) {
		logs := captureDefaultLogs(t)
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			h := LimitCalls(leaveLimiter{leave: cancel}, RateLimitConfig{CallsPerMinute: 300})(http.NotFoundHandler())
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/secrets/x/files/y", nil))
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("client left: %d %q, want the existing 400", rec.Code, rec.Body.String())
			}
		})
		if entries := errorEntries(t, logs.String()); len(entries) != 0 {
			t.Fatalf("client left logged %d error lines, want 0:\n%s", len(entries), logs.String())
		}
	})
}

// TestFileStoreErrorLogsInnermostTypeWithoutID checks the log of a failed file
// route: the innermost error type, never the fmt wrapper, and no message that
// could quote a secret id.
func TestFileStoreErrorLogsInnermostTypeWithoutID(t *testing.T) {
	logs := captureDefaultLogs(t)
	const id = "c2VjcmV0LWlkLTEyMzQ1Njc4OTAxMjM0"
	err := fmt.Errorf("store key sb:{%s}: %w", id, errors.New("dial failed for sb:{"+id+"}"))
	rec := httptest.NewRecorder()
	writeFileStoreError(rec, "secret: upload check failed", err)
	if rec.Code != http.StatusServiceUnavailable || rec.Body.String() != uniform503 {
		t.Fatalf("answer = %d %q, want 503 %q", rec.Code, rec.Body.String(), uniform503)
	}
	entries := errorEntries(t, logs.String())
	if len(entries) != 1 {
		t.Fatalf("error lines = %d, want 1:\n%s", len(entries), logs.String())
	}
	if typ := entries[0]["error_type"]; typ != "*errors.errorString" {
		t.Fatalf("error_type = %v, want *errors.errorString:\n%s", typ, logs.String())
	}
	if strings.Contains(logs.String(), id) {
		t.Fatalf("log leaks the id:\n%s", logs.String())
	}
}

// TestCountFaultLogsItsCause checks that a failed counter names what broke it
// and not only that a counter failed.
func TestCountFaultLogsItsCause(t *testing.T) {
	logs := captureDefaultLogs(t)
	_ = storeError(countFault{err: fmt.Errorf("count: %w", context.DeadlineExceeded)})
	entries := errorEntries(t, logs.String())
	if len(entries) != 1 || entries[0]["error_type"] != "context.deadlineExceededError" {
		t.Fatalf("logs = %s, want one line with the cause", logs.String())
	}
}
