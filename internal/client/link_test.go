package client

import (
	"errors"
	"strings"
	"testing"

	"github.com/crstian19/sealbox/internal/store"
	"github.com/crstian19/sealbox/internal/suite1"
	"github.com/crstian19/sealbox/internal/suite2"
)

// TestParseLink covers the four link shapes of the protocol and the ways a
// link can be wrong.
func TestParseLink(t *testing.T) {
	id := zerosID()
	key := b64u(make([]byte, suite1.KeySize))
	hpk := b64u(make([]byte, suite2.HPKSize))

	t.Run("secret link", func(t *testing.T) {
		l, err := parseLink("https://sealbox.example/s/" + id + "#1." + key)
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		if l.kind != linkSecret || l.origin != "https://sealbox.example" || l.id != id {
			t.Fatalf("link = %+v", l)
		}
		if len(l.key) != suite1.KeySize || len(l.idBytes) != store.IDSize {
			t.Fatalf("sizes = %d, %d", len(l.key), len(l.idBytes))
		}
	})

	t.Run("manage link", func(t *testing.T) {
		l, err := parseLink("https://sealbox.example/s/" + id + "/manage#1." + key)
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		if l.kind != linkManage {
			t.Fatalf("kind = %v, want linkManage", l.kind)
		}
		if len(l.manage) != store.TokenSize {
			t.Fatalf("token size = %d, want %d", len(l.manage), store.TokenSize)
		}
	})

	t.Run("public request link", func(t *testing.T) {
		l, err := parseLink("https://sealbox.example/r/" + id + "#2." + hpk + "." + key)
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		if l.kind != linkRequestPublic || len(l.hpk) != suite2.HPKSize || len(l.r) != suite1.KeySize {
			t.Fatalf("link = %+v", l)
		}
	})

	t.Run("private request link", func(t *testing.T) {
		l, err := parseLink("https://sealbox.example/r/" + id + "/open#2." + key)
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		if l.kind != linkRequestPrivate || len(l.m) != suite1.KeySize {
			t.Fatalf("link = %+v", l)
		}
	})

	t.Run("origin keeps the port", func(t *testing.T) {
		l, err := parseLink("http://127.0.0.1:8080/s/" + id + "#1." + key)
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		if l.origin != "http://127.0.0.1:8080" {
			t.Fatalf("origin = %q", l.origin)
		}
	})

	invalid := []struct{ name, link, want string }{
		{"empty", " ", "empty"},
		{"no scheme", "sealbox.example/s/" + id, "https://"},
		{"ftp", "ftp://sealbox.example/s/" + id + "#1." + key, "https://"},
		{"no host", "https:///s/" + id + "#1." + key, "no host"},
		{"unknown path", "https://sealbox.example/x/" + id + "#1." + key, "expected"},
		{"id too short", "https://sealbox.example/s/AAAA#1." + key, "id must be"},
		{"id not base64", "https://sealbox.example/s/!!!!!!!!!!!!!!!!!!!!!!#1." + key, "id must be"},
		{"key too short", "https://sealbox.example/s/" + id + "#1.AAAA", "key must be"},
		{"non canonical key", "https://sealbox.example/s/" + id + "#1." + key[:len(key)-1] + "B", "base64url"},
		{"manage link without token", "https://sealbox.example/s/" + id + "/manage", "no token"},
		{"manage link with a short token", "https://sealbox.example/s/" + id + "/manage#1.AAAA", "token must be"},
	}
	for _, tt := range invalid {
		t.Run(tt.name, func(t *testing.T) {
			_, err := parseLink(tt.link)
			if !errors.Is(err, ErrInvalidLink) {
				t.Fatalf("error = %v, want a link error", err)
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %q, want it to contain %q", err, tt.want)
			}
		})
	}
}

// TestParseLinkRejectsWrongKindsForEachCommand keeps the four shapes apart.
func TestParseLinkRejectsWrongKindsForEachCommand(t *testing.T) {
	id := zerosID()
	key := b64u(make([]byte, suite1.KeySize))
	hpk := b64u(make([]byte, suite2.HPKSize))
	secret := "https://sealbox.example/s/" + id + "#1." + key
	manage := "https://sealbox.example/s/" + id + "/manage#1." + key
	public := "https://sealbox.example/r/" + id + "#2." + hpk + "." + key
	private := "https://sealbox.example/r/" + id + "/open#2." + key

	tests := []struct {
		name  string
		parse func(string) (link, error)
		link  string
		ok    bool
	}{
		{"open accepts a secret link", parseSecretLink, secret, true},
		{"open refuses a manage link", parseSecretLink, manage, false},
		{"open refuses a public request link", parseSecretLink, public, false},
		{"open refuses a private request link", parseSecretLink, private, false},
		{"respond accepts a public request link", parsePublicRequestLink, public, true},
		{"respond refuses a private request link", parsePublicRequestLink, private, false},
		{"respond refuses a secret link", parsePublicRequestLink, secret, false},
		{"answer accepts a private request link", parsePrivateRequestLink, private, true},
		{"answer refuses a public request link", parsePrivateRequestLink, public, false},
		{"answer refuses a secret link", parsePrivateRequestLink, secret, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := tt.parse(tt.link)
			if tt.ok && err != nil {
				t.Fatalf("error = %v, want nil", err)
			}
			if !tt.ok && (!errors.Is(err, ErrInvalidLink)) {
				t.Fatalf("error = %v, want a link error", err)
			}
		})
	}
}

// TestNormalizeServer is the HTTPS-only rule: plain HTTP is accepted on
// loopback only.
func TestNormalizeServer(t *testing.T) {
	ok := []struct{ in, want string }{
		{"https://sealbox.example", "https://sealbox.example"},
		{"https://sealbox.example:8443", "https://sealbox.example:8443"},
		{"https://sealbox.example/", "https://sealbox.example"},
		{"http://127.0.0.1:8080", "http://127.0.0.1:8080"},
		{"http://localhost:3000", "http://localhost:3000"},
		{"http://[::1]:3000", "http://[::1]:3000"},
		{"http://LOCALHOST", "http://LOCALHOST"},
	}
	for _, tt := range ok {
		t.Run(tt.in, func(t *testing.T) {
			got, err := normalizeServer(tt.in)
			if err != nil {
				t.Fatalf("normalize: %v", err)
			}
			if got != tt.want {
				t.Fatalf("normalize(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}

	bad := []struct {
		in   string
		want string
		code Code
		exit int
	}{
		{"", "not a server URL", CodeUsage, ExitUsage},
		{"sealbox.example", "not a server URL", CodeUsage, ExitUsage},
		{"http://sealbox.example", "plain HTTP", CodePlainHTTP, ExitRefused},
		{"http://192.168.1.10:8080", "plain HTTP", CodePlainHTTP, ExitRefused},
		{"ftp://sealbox.example", "unsupported scheme", CodeUsage, ExitUsage},
		{"https://sealbox.example/app", "must not carry a path", CodeUsage, ExitUsage},
		{"https://sealbox.example?x=1", "must not carry a query", CodeUsage, ExitUsage},
		{"https://sealbox.example#frag", "must not carry a query", CodeUsage, ExitUsage},
	}
	for _, tt := range bad {
		t.Run(tt.in, func(t *testing.T) {
			_, err := normalizeServer(tt.in)
			if err == nil {
				t.Fatalf("normalize(%q) succeeded", tt.in)
			}
			code, exit := Classify(err)
			if code != tt.code || exit != tt.exit {
				t.Fatalf("classify = %s/%d, want %s/%d", code, exit, tt.code, tt.exit)
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %q, want it to contain %q", err, tt.want)
			}
		})
	}
}

// TestLinkBuilders keeps the printed links in the documented shapes.
func TestLinkBuilders(t *testing.T) {
	id := zerosID()
	key := make([]byte, suite1.KeySize)

	if got, want := secretLinkURL("https://s.example", id, key), "https://s.example/s/"+id+"#1."+b64u(key); got != want {
		t.Fatalf("secretLinkURL = %q, want %q", got, want)
	}
	if got, want := manageLinkURL("https://s.example", id, "tok"), "https://s.example/s/"+id+"/manage#1.tok"; got != want {
		t.Fatalf("manageLinkURL = %q, want %q", got, want)
	}
	public, private, err := requestLinkURLs("https://s.example", id, make([]byte, suite2.HPKSize), key, key)
	if err != nil {
		t.Fatalf("requestLinkURLs: %v", err)
	}
	if !strings.HasPrefix(public, "https://s.example/r/"+id+"#2.") {
		t.Fatalf("public = %q", public)
	}
	if !strings.HasPrefix(private, "https://s.example/r/"+id+"/open#2.") {
		t.Fatalf("private = %q", private)
	}
}

// zerosID is a shape-valid id text (16 zero bytes) for links that only need a
// URL, not a live secret.
func zerosID() string {
	return b64u(make([]byte, store.IDSize))
}
