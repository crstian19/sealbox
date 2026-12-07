package cli

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/crstian19/sealbox/internal/store"

	"github.com/crstian19/sealbox/internal/client"
)

// TestOpenIsUniformlyNotFound proves every unreachable state prints the same
// message and nothing on stdout (§5).
func TestOpenIsUniformlyNotFound(t *testing.T) {
	e := newTestEnv(t)
	link := e.share("one view only")

	first := e.runOK("", "open", link)
	if first.stdout != "one view only" {
		t.Fatalf("stdout = %q", first.stdout)
	}

	used := e.run("", "open", link)
	e.wantsNotFound(used, "already opened")

	// An unknown id and a wrong key on an existing id must be the same 404.
	unknown := e.run("", "open", e.server.URL+"/s/"+zerosID()+"#1."+b64u(make([]byte, 32)))
	e.wantsNotFound(unknown, "unknown id")
	base := strings.SplitN(link, "#", 2)[0]
	wrongKey := e.run("", "open", base+"#1."+b64u(make([]byte, 32)))
	e.wantsNotFound(wrongKey, "wrong key")

	// Byte-identical messages: the user cannot tell the states apart.
	for _, res := range []result{unknown, wrongKey} {
		if res.stderr != used.stderr {
			t.Fatalf("messages differ between states: %q and %q", used.stderr, res.stderr)
		}
	}
}

// TestOpenBadLinks refuses links the CLI cannot use, before any API call.
func TestOpenBadLinks(t *testing.T) {
	otherKey := b64u(make([]byte, 32))
	tests := []struct {
		name string
		link string
		want string // substring of the error
	}{
		{"empty", "", "empty"},
		{"not a url", "definitely not a link", "https://"},
		{"no scheme", "sealbox.example/s/" + zerosID() + "#1." + otherKey, "https://"},
		{"bad id", "https://sealbox.example/s/short#1." + otherKey, "id must be"},
		{"no fragment", "https://sealbox.example/s/" + zerosID(), "no key"},
		{"wrong fragment version", "https://sealbox.example/s/" + zerosID() + "#2." + otherKey, "#1"},
		{"short key", "https://sealbox.example/s/" + zerosID() + "#1.AAAA", "key must be"},
		{"padded key", "https://sealbox.example/s/" + zerosID() + "#1." + otherKey + "=", "base64url"},
		{"path prefix", "https://sealbox.example/app/s/" + zerosID() + "#1." + otherKey, "expected"},
		{"public request link", "https://sealbox.example/r/" + zerosID() + "#2." + b64u(make([]byte, 32)) + "." + otherKey, "request link"},
		{"private request link", "https://sealbox.example/r/" + zerosID() + "/open#2." + otherKey, "request link"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newTestEnv(t)
			before := e.server.requests.Load()
			res := e.run("", "open", tt.link)
			if res.err == nil {
				t.Fatalf("open of %q succeeded", tt.link)
			}
			if !errors.Is(res.err, client.ErrInvalidLink) {
				t.Fatalf("error = %v, want a link error", res.err)
			}
			if !strings.Contains(res.err.Error(), tt.want) {
				t.Fatalf("error = %q, want it to contain %q", res.err, tt.want)
			}
			if e.server.requests.Load() != before {
				t.Fatal("an invalid link still called the API")
			}
		})
	}
}

// TestOpenRefusesPlainHTTPToAnotherHost keeps the key off the wire: plain HTTP
// is only accepted on loopback.
func TestOpenRefusesPlainHTTPToAnotherHost(t *testing.T) {
	e := newTestEnv(t)
	link := "http://sealbox.example/s/" + zerosID() + "#1." + b64u(make([]byte, 32))
	before := e.server.requests.Load()
	res := e.run("", "open", link)
	if res.err == nil {
		t.Fatal("open over plain HTTP to a public host succeeded")
	}
	if code, exit := client.Classify(res.err); code != client.CodePlainHTTP || exit != client.ExitRefused {
		t.Fatalf("classify = %s/%d, want %s/%d", code, exit, client.CodePlainHTTP, client.ExitRefused)
	}
	if !strings.Contains(res.err.Error(), "plain HTTP") {
		t.Fatalf("error = %q, want it to explain the HTTP refusal", res.err)
	}
	if e.server.requests.Load() != before {
		t.Fatal("the refused link still made a request")
	}
}

// stubServer serves one canned API response per test.
func stubServer(t *testing.T, handler http.HandlerFunc) *testEnv {
	t.Helper()
	stub := httptest.NewServer(handler)
	t.Cleanup(stub.Close)
	return &testEnv{t: t, server: &testServer{Server: stub}, env: map[string]string{}}
}

// TestOpenRefusesFileSecretsBeforeTheView: attachments need a file sink the
// CLI does not have, and the refusal must come before `read` spends a view
// (§3.6).
func TestOpenRefusesFileSecretsBeforeTheView(t *testing.T) {
	var reads atomic.Int64
	e := stubServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/meta"):
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"kdf":null,"expires_at":"2030-01-01T00:00:00Z","views_left":1,"files":[{"padded_size":1024}]}`)
		case strings.HasSuffix(r.URL.Path, "/read"):
			reads.Add(1)
			w.WriteHeader(http.StatusInternalServerError)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	link := e.server.URL + "/s/" + zerosID() + "#1." + b64u(make([]byte, 32))
	res := e.run("", "open", link)
	if res.err == nil || !strings.Contains(res.err.Error(), "file attachments") {
		t.Fatalf("error = %v, want a refusal for a secret with files", res.err)
	}
	if reads.Load() != 0 {
		t.Fatal("open spent a view on a secret it cannot save")
	}
}

// TestOpenRejectsHostileArgon2Parameters refuses metadata outside the range of
// the client (§3.3) and never reads.
func TestOpenRejectsHostileArgon2Parameters(t *testing.T) {
	var reads atomic.Int64
	e := stubServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/meta"):
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"kdf":{"m_kib":4194304,"t":3,"p":1,"salt":"`+b64u(make([]byte, 16))+`"},`+
				`"expires_at":"2030-01-01T00:00:00Z","views_left":1}`)
		case strings.HasSuffix(r.URL.Path, "/read"):
			reads.Add(1)
			w.WriteHeader(http.StatusInternalServerError)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	link := e.server.URL + "/s/" + zerosID() + "#1." + b64u(make([]byte, 32))
	res := e.run("", "open", link)
	if res.err == nil || !strings.Contains(res.err.Error(), "Argon2") {
		t.Fatalf("error = %v, want a refusal of the hostile KDF parameters", res.err)
	}
	if reads.Load() != 0 {
		t.Fatal("open read a secret whose KDF parameters it rejected")
	}
	if e.passwordPrompts != 0 {
		t.Fatal("open asked for a password before validating the KDF parameters")
	}
}

// TestOpenAsksForThePasswordOnlyWhenTheSecretHasOne covers the metadata path.
func TestOpenAsksForThePasswordOnlyWhenTheSecretHasOne(t *testing.T) {
	e := newTestEnv(t)
	e.password = "pw"
	link := e.share("with a password", "--password")
	if e.passwordPrompts != 1 {
		t.Fatalf("prompts after share = %d, want 1", e.passwordPrompts)
	}
	if res := e.runOK("", "open", link); res.stdout != "with a password" {
		t.Fatalf("stdout = %q", res.stdout)
	}
	if e.passwordPrompts != 2 {
		t.Fatalf("prompts = %d, want one for share and one for open", e.passwordPrompts)
	}
}

// zerosID is a shape-valid id text (16 zero bytes) for links that only need a
// URL, not a live secret.
func zerosID() string {
	return b64u(make([]byte, store.IDSize))
}
