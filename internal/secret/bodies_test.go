package secret

// JSON bodies are refused before they are buffered (§9): a request that cannot
// succeed, a client over its rate and a process at its budget cost no memory.

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/crstian19/sealbox/internal/ratelimit"
	"github.com/crstian19/sealbox/internal/store"
)

// unreadBody fails the test when the server reads it.
func unreadBody(t *testing.T) io.Reader {
	return readerFunc(func([]byte) (int, error) {
		t.Error("the body was read")
		return 0, io.EOF
	})
}

// sendBody sends size bytes of body from ip.
func sendBody(h http.Handler, ip, method, path, auth string, size int64, body io.Reader) *httptest.ResponseRecorder {
	req := httptest.NewRequestWithContext(context.Background(), method, path, body)
	req.RemoteAddr = net.JoinHostPort(ip, "1234")
	req.ContentLength = size
	req.Header.Set("Content-Type", "application/json")
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// bodyRoutes are the routes that take a token and a JSON body.
func bodyRoutes() []struct{ method, path string } {
	id := encode(bytes.Repeat([]byte{0x31}, store.IDSize))
	return []struct{ method, path string }{
		{http.MethodPut, "/api/secrets/" + id},
		{http.MethodPut, "/api/requests/" + id},
		{http.MethodPost, "/api/requests/" + id + "/response"},
		{http.MethodPut, "/api/requests/" + id + "/response"},
		{http.MethodPut, "/api/requests/" + id + "/response/complete"},
	}
}

func bodyServer(clk *fakeClock, rlCfg RateLimitConfig) http.Handler {
	return bothFlowsServer(store.NewMemory(clk), store.NewRequestMemory(clk), ratelimit.NewMemLimiter(clk, 0), rlCfg)
}

func TestBadTokenIsRefusedBeforeTheBody(t *testing.T) {
	h := bodyServer(quotaClock(), RateLimitConfig{})
	const want = `{"title":"Not Found","status":404,"detail":"Not Found"}` + "\n"
	good := "Sealbox " + encode(make([]byte, store.TokenSize))
	for _, rt := range bodyRoutes() {
		for _, auth := range []string{"", "Sealbox short", "Bearer " + encode(make([]byte, store.TokenSize))} {
			rec := sendBody(h, "198.51.100.1", rt.method, rt.path, auth, 1<<10, unreadBody(t))
			if rec.Code != http.StatusNotFound || rec.Body.String() != want {
				t.Fatalf("%s %s with %q: %d %q", rt.method, rt.path, auth, rec.Code, rec.Body)
			}
		}
		bad := strings.Replace(rt.path, encode(bytes.Repeat([]byte{0x31}, store.IDSize)), "notanid", 1)
		if rec := sendBody(h, "198.51.100.1", rt.method, bad, good, 1<<10, unreadBody(t)); rec.Code != http.StatusNotFound || rec.Body.String() != want {
			t.Fatalf("%s %s: %d %q", rt.method, bad, rec.Code, rec.Body)
		}
	}
	// A well-formed wrong token gets the same bytes from the store.
	env := `{"lookup_hash":"` + encode(make([]byte, 32)) + `","read_hash":"` + encode(make([]byte, 32)) + `","envelope":"AQ"}`
	rec := sendBody(h, "198.51.100.1", http.MethodPut, bodyRoutes()[0].path, good, int64(len(env)), strings.NewReader(env))
	if rec.Code != http.StatusNotFound || rec.Body.String() != want {
		t.Fatalf("wrong token: %d %q", rec.Code, rec.Body)
	}
}

func TestBodySizePerRoute(t *testing.T) {
	h := bodyServer(quotaClock(), RateLimitConfig{})
	auth := "Sealbox " + encode(make([]byte, store.TokenSize))
	routes := append(bodyRoutes(), struct{ method, path string }{http.MethodPost, "/api/secrets"})
	envelope := envelopeBody(MaxEnvelopeBytes(fileConfig().MaxTextBytes, fileConfig().MaxFiles))
	response := envelopeBody(MaxResponseEnvelopeBytes(defaultRequestTestConfig.MaxTextBytes, defaultRequestTestConfig.MaxFiles))
	limits := []int64{envelope, smallBody, smallBody, response, response, smallBody}
	for i, rt := range routes {
		rec := sendBody(h, fmt.Sprintf("198.51.100.%d", i), rt.method, rt.path, auth, limits[i]+1, unreadBody(t))
		if rec.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("%s %s with %d bytes: %d %s, want 413", rt.method, rt.path, limits[i]+1, rec.Code, rec.Body)
		}
		// At the limit the body is read, and refused for what it says.
		rec = sendBody(h, fmt.Sprintf("198.51.100.%d", i), rt.method, rt.path, auth, limits[i], bytes.NewReader(make([]byte, limits[i])))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s %s with %d bytes: %d %s, want 400", rt.method, rt.path, limits[i], rec.Code, rec.Body)
		}
	}
}

// TestLargestBodiesFit: what the limits are sized for is accepted.
func TestLargestBodiesFit(t *testing.T) {
	clk := quotaClock()
	cfg := fileConfig()
	cfg.MaxFiles = store.MaxFiles
	h := bothFlowsServerWith(store.NewMemory(clk), nil, cfg, RequestConfig{}, nil, RateLimitConfig{})
	files := make([]string, 0, store.MaxFiles)
	for range store.MaxFiles {
		files = append(files, fmt.Sprintf(`{ "file_id": %q, "padded_size": 1048576 }`, encode(randomID())))
	}
	body := `{"views": 100, "expiry_seconds": 604800, "max_failed_attempts": 0, "files": [` + strings.Join(files, ", ") + `]}`
	if rec := doFrom(h, "198.51.100.1", http.MethodPost, "/api/secrets", body, nil); rec.Code != http.StatusOK {
		t.Fatalf("50 files in %d bytes: %d %s", len(body), rec.Code, rec.Body)
	}

	var out reserveResponse
	decode(t, doFrom(h, "198.51.100.1", http.MethodPost, "/api/secrets", `{}`, nil), &out)
	body = fmt.Sprintf(`{"lookup_hash":%q,"read_hash":%q,"kdf":{"m_kib":65536,"t":3,"p":1,"salt":%q},"envelope":%q}`,
		encode(make([]byte, 32)), encode(make([]byte, 32)), encode(make([]byte, 16)), encode(make([]byte, MaxEnvelopeBytes(cfg.MaxTextBytes, cfg.MaxFiles))))
	rec := doFrom(h, "198.51.100.1", http.MethodPut, "/api/secrets/"+out.ID, body, map[string]string{"Authorization": "Sealbox " + out.CreatorToken})
	if rec.Code != http.StatusNoContent {
		t.Fatalf("largest envelope in %d bytes: %d %s", len(body), rec.Code, rec.Body)
	}
}

// TestCreationAttemptsCountAsCalls: the creation limit only counts valid
// reservations, so the attempts count against the calls of the client, before
// the body is read. The calls that name a record are counted once, by
// LimitCalls, and not again here.
func TestCreationAttemptsCountAsCalls(t *testing.T) {
	h := bodyServer(quotaClock(), RateLimitConfig{CallsPerMinute: 3, CreatePerIP: 30})
	const ip = "198.51.100.1"
	for i := range 3 {
		if rec := sendBody(h, ip, http.MethodPost, "/api/secrets", "", 5, strings.NewReader("{bad}")); rec.Code != http.StatusBadRequest {
			t.Fatalf("attempt %d: %d %s", i+1, rec.Code, rec.Body)
		}
	}
	rec := sendBody(h, ip, http.MethodPost, "/api/secrets", "", 5, unreadBody(t))
	if rec.Code != http.StatusTooManyRequests || rec.Body.String() != uniform429 || rec.Header().Get("Retry-After") != "60" {
		t.Fatalf("over the limit: %d %q %v", rec.Code, rec.Body, rec.Header())
	}
	rt := bodyRoutes()[0]
	auth := "Sealbox " + encode(make([]byte, store.TokenSize))
	for i := range 3 {
		if rec := sendBody(h, "198.51.100.2", rt.method, rt.path, auth, 2, strings.NewReader("{}")); rec.Code == http.StatusTooManyRequests {
			t.Fatalf("call %d of 3 refused: a call that names a record was counted twice", i+1)
		}
	}
}

// TestBufferedBodiesPerProcess holds maximum-size bodies open from many
// addresses until the budget is full: the next large one gets the uniform 503,
// and a body of the usual size still goes through.
func TestBufferedBodiesPerProcess(t *testing.T) {
	h := bodyServer(quotaClock(), RateLimitConfig{})
	rt := bodyRoutes()[0]
	auth := "Sealbox " + encode(make([]byte, store.TokenSize))
	size := envelopeBody(MaxEnvelopeBytes(fileConfig().MaxTextBytes, fileConfig().MaxFiles))
	release := make(chan struct{})
	var started, done sync.WaitGroup
	for i := range int(maxBufferedBodies / size) {
		started.Add(1)
		done.Go(func() {
			var once sync.Once
			sendBody(h, fmt.Sprintf("198.51.%d.%d", i/256, i%256), rt.method, rt.path, auth, size, readerFunc(func([]byte) (int, error) {
				once.Do(started.Done)
				<-release
				return 0, io.ErrUnexpectedEOF
			}))
		})
	}
	started.Wait()
	rec := sendBody(h, "203.0.113.1", rt.method, rt.path, auth, size, unreadBody(t))
	if rec.Code != http.StatusServiceUnavailable || rec.Body.String() != uniform503 || rec.Header().Get("Retry-After") != "5" {
		t.Errorf("over the budget: %d %q %v", rec.Code, rec.Body, rec.Header())
	}
	if rec := doFrom(h, "203.0.113.1", http.MethodPost, "/api/secrets", `{"views":1}`, nil); rec.Code != http.StatusOK {
		t.Errorf("small body next to the large ones: %d %s", rec.Code, rec.Body)
	}
	close(release)
	done.Wait()
	if rec := sendBody(h, "203.0.113.1", rt.method, rt.path, auth, size, bytes.NewReader(make([]byte, size))); rec.Code != http.StatusBadRequest {
		t.Fatalf("after the others ended: %d %s", rec.Code, rec.Body)
	}
}
