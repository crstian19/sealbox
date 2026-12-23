package cli

import (
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/crstian19/sealbox/internal/client"
)

// A file that changes while it is uploaded answers nothing, and the error says
// the request opens again after the reservation lapses.
func TestRespondFileSizeChange(t *testing.T) {
	e := newFilesEnv(t)
	public, _, _ := e.requestLinks()
	path := source(t, "log", strings.Repeat("x", 4096))
	var completes, truncateErr atomic.Int64
	e.client = &http.Client{Transport: roundTripper(func(r *http.Request) (*http.Response, error) {
		if r.Method == http.MethodPut && strings.HasSuffix(r.URL.Path, "/response/complete") {
			completes.Add(1)
		}
		if r.Method == http.MethodPut && strings.Contains(r.URL.Path, "/response/files/") && truncateErr.Add(1) == 1 {
			if err := os.Truncate(path, 10); err != nil {
				return nil, err
			}
		}
		return http.DefaultTransport.RoundTrip(r)
	})}
	res := e.run("", "respond", "--json", "--file", path, public)
	fail := e.failureOf(res, "error")
	msg, _ := fail["message"].(string)
	for _, want := range []string{"changed size", "request opens again after the reservation lapses"} {
		if !strings.Contains(msg, want) {
			t.Fatalf("message = %q, want %q", msg, want)
		}
	}
	if completes.Load() != 0 {
		t.Fatalf("completes = %d, want none", completes.Load())
	}
}

// H(pk) is checked before the limits or a declaration: a tampered link with
// files sends nothing beyond the key fetch.
func TestRespondTamperedHPKWithFilesSendsNothing(t *testing.T) {
	e := newFilesEnv(t)
	public, _, _ := e.requestLinks()
	before := e.server.requests.Load()
	postsBefore := e.server.posts.Load()
	res := e.run("", "respond", "--json", "--file", source(t, "a", "x"), tamperHPK(t, public))
	e.failureOf(res, string(client.CodeKeyMismatch))
	if got := e.server.requests.Load() - before; got != 1 {
		t.Fatalf("%d API calls after a tampered link, want only the key fetch", got)
	}
	if got := e.server.posts.Load(); got != postsBefore {
		t.Fatalf("POSTs after a tampered link = %d, want %d", got, postsBefore)
	}
}
