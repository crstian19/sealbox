package cli

import (
	"errors"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/crstian19/sealbox/internal/suite2"

	"github.com/crstian19/sealbox/internal/client"
)

// publicRequestPattern is the exact shape of a public request link (§4.2).
var publicRequestPattern = regexp.MustCompile(`^http://127\.0\.0\.1:\d+/r/[A-Za-z0-9_-]{22}#2\.[A-Za-z0-9_-]{43}\.[A-Za-z0-9_-]{43}$`)

// privateRequestPattern is the exact shape of a private request link (§4.2).
var privateRequestPattern = regexp.MustCompile(`^http://127\.0\.0\.1:\d+/r/[A-Za-z0-9_-]{22}/open#2\.[A-Za-z0-9_-]{43}$`)

// TestRequestRespondAnswer runs the whole request flow across both sides.
func TestRequestRespondAnswer(t *testing.T) {
	e := newTestEnv(t)
	public, private, stderr := e.requestLinks()
	if !publicRequestPattern.MatchString(public) {
		t.Fatalf("public link = %q", public)
	}
	if !privateRequestPattern.MatchString(private) {
		t.Fatalf("private link = %q", private)
	}
	// The private link is the only key to the answer, so the warning is part
	// of the contract and lives on stderr next to it.
	for _, want := range []string{"Public link", "Private link", "stored nowhere else"} {
		if !strings.Contains(stderr, want) {
			t.Fatalf("stderr = %q, want it to contain %q", stderr, want)
		}
	}

	// The sender answers from stdin, verbatim.
	sent := e.runOK("the answer is 42\nsecond line\n", "respond", public)
	if sent.stdout != "" {
		t.Fatalf("respond stdout = %q, want nothing", sent.stdout)
	}
	if !strings.Contains(sent.stderr, "Response sent") {
		t.Fatalf("respond stderr = %q", sent.stderr)
	}

	// The requester reads it once.
	answer := e.runOK("", "answer", private)
	if answer.stdout != "the answer is 42\nsecond line\n" {
		t.Fatalf("answer printed %q", answer.stdout)
	}

	// Reading burns the response, and first write wins for the sender.
	e.wantsNotFound(e.run("", "answer", private), "second answer")
	e.wantsNotFound(e.run("again", "respond", public), "second respond")
}

// TestRespondTwiceIsNotFound answers twice while the response is still
// unread: the first write wins (§4.3).
func TestRespondTwiceIsNotFound(t *testing.T) {
	e := newTestEnv(t)
	public, _, _ := e.requestLinks()
	e.runOK("first", "respond", public)
	e.wantsNotFound(e.run("second", "respond", public), "second respond")
}

// TestRespondTamperedHPKSendsNothing proves the sender checks H(pk) before it
// encrypts and that a mismatch uploads nothing (§4.2).
func TestRespondTamperedHPKSendsNothing(t *testing.T) {
	e := newTestEnv(t)
	public, _, _ := e.requestLinks()

	u, err := url.Parse(public)
	if err != nil {
		t.Fatalf("parse the public link: %v", err)
	}
	hpk, r, err := suite2.ParsePublicFragment(u.Fragment)
	if err != nil {
		t.Fatalf("parse the fragment: %v", err)
	}
	hpk[0] ^= 0xff
	fragment, err := suite2.PublicFragment(hpk, r)
	if err != nil {
		t.Fatalf("rebuild the fragment: %v", err)
	}
	tampered := u.Scheme + "://" + u.Host + u.Path + "#" + fragment

	before := e.server.puts.Load()
	res := e.run("the answer", "respond", tampered)
	if res.err == nil {
		t.Fatal("respond accepted a link whose H(pk) does not match the server key")
	}
	if !strings.Contains(res.err.Error(), "H(pk)") {
		t.Fatalf("error = %q, want it to name the H(pk) mismatch", res.err)
	}
	if got := e.server.puts.Load(); got != before {
		t.Fatalf("PUTs after a tampered respond = %d, want %d: nothing must be sent", got, before)
	}

	// The real link still works, so only the fingerprint stopped the run.
	if res := e.runOK("the answer", "respond", public); res.stdout != "" {
		t.Fatalf("respond stdout = %q", res.stdout)
	}
}

// TestRespondRefusesEmptyAnswer mirrors the browser, which will not send an
// empty answer either.
func TestRespondRefusesEmptyAnswer(t *testing.T) {
	e := newTestEnv(t)
	public, _, _ := e.requestLinks()
	before := e.server.puts.Load()
	res := e.run(" \n\t\n", "respond", public)
	if res.err == nil || ExitCode(res.err) != client.ExitUsage {
		t.Fatalf("error = %v, want a usage error for an empty answer", res.err)
	}
	if !strings.Contains(res.err.Error(), "--text") {
		t.Fatalf("error = %v, want usage words naming --text", res.err)
	}
	if e.server.puts.Load() != before {
		t.Fatal("an empty answer still uploaded an envelope")
	}
}

// TestRespondBadLinks refuses links of the wrong kind without a request.
func TestRespondBadLinks(t *testing.T) {
	e := newTestEnv(t)
	public, private, _ := e.requestLinks()
	secret := e.share("not a request")
	tests := []struct {
		name string
		link string
		want string
	}{
		{"private link", private, "private link"},
		{"secret link", secret, "not a request link"},
		{"public link without fragment", strings.SplitN(public, "#", 2)[0], "#2.<H(pk)>.<R>"},
		{"public link with one part", strings.SplitN(public, "#", 2)[0] + "#2." + b64u(make([]byte, 32)), "H(pk)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			before := e.server.requests.Load()
			res := e.run("answer", "respond", tt.link)
			if res.err == nil || !errors.Is(res.err, client.ErrInvalidLink) {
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

// TestAnswerBadLinks refuses everything that is not a private link.
func TestAnswerBadLinks(t *testing.T) {
	e := newTestEnv(t)
	public, _, _ := e.requestLinks()
	tests := []struct {
		name string
		link string
		want string
	}{
		{"public link", public, "public link you give away"},
		{"secret link", e.share("a secret"), "not a request link"},
		{"private link without fragment", strings.SplitN(public, "#", 2)[0] + "/open", "#2.<M>"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := e.run("", "answer", tt.link)
			if res.err == nil || !errors.Is(res.err, client.ErrInvalidLink) {
				t.Fatalf("error = %v, want a link error", res.err)
			}
			if !strings.Contains(res.err.Error(), tt.want) {
				t.Fatalf("error = %q, want it to contain %q", res.err, tt.want)
			}
		})
	}
}

// TestRequestTTL checks the TTL flag against the server cap.
func TestRequestTTL(t *testing.T) {
	e := newTestEnv(t)
	for _, ttl := range []string{"1h", "3d"} {
		if public, _, _ := e.requestLinks("--ttl", ttl); !publicRequestPattern.MatchString(public) {
			t.Fatalf("--ttl %s public link = %q", ttl, public)
		}
	}

	for _, ttl := range []string{"800h", "500ms", "1d12h", "0d", "-1d"} {
		res := e.run("", "request", "--server", e.server.URL, "--ttl", ttl)
		if res.err == nil {
			t.Fatalf("request --ttl %s succeeded", ttl)
		}
		if ExitCode(res.err) != client.ExitUsage || !strings.Contains(res.err.Error(), "--ttl") {
			t.Fatalf("error = %v, want a usage error naming --ttl", res.err)
		}
	}
}

// TestRequestNeedsAServer keeps `request` from guessing a server.
func TestRequestNeedsAServer(t *testing.T) {
	e := newTestEnv(t)
	res := e.run("", "request")
	if res.err == nil || ExitCode(res.err) != client.ExitUsage {
		t.Fatalf("error = %v, want a usage error", res.err)
	}
}
