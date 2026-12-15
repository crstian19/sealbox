package cli

import (
	"errors"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/crstian19/sealbox/internal/client"
)

// secretLinkPattern is the exact shape of a one-time link (§3.2).
var secretLinkPattern = regexp.MustCompile(`^http://127\.0\.0\.1:\d+/s/[A-Za-z0-9_-]{22}#1\.[A-Za-z0-9_-]{43}$`)

// TestShareOpenRoundTrip seals a text secret and opens it once.
func TestShareOpenRoundTrip(t *testing.T) {
	e := newTestEnv(t)
	text := "usuario: admin\nclave: Hk7!vR2#pLq9 <script>alert(1)</script>"

	link := e.share(text)
	if !secretLinkPattern.MatchString(link) {
		t.Fatalf("share printed %q, which is not a link like /s/<id>#1.<key>", link)
	}
	if res := e.runOK("", "open", link); res.stdout != text {
		t.Fatalf("open printed %q, want %q", res.stdout, text)
	}
	if res := e.run("", "open", link); res.err == nil {
		t.Fatal("the second open succeeded, but the secret defaults to one view")
	}
}

// TestSharePrintsNothingButTheLink keeps stdout parseable: one link, one line.
func TestSharePrintsNothingButTheLink(t *testing.T) {
	e := newTestEnv(t)
	res := e.runOK("", "share", "--server", e.server.URL, "--text", "pipe me")
	if strings.Count(res.stdout, "\n") != 1 || !strings.HasSuffix(res.stdout, "\n") {
		t.Fatalf("stdout = %q, want exactly one line", res.stdout)
	}
	if res.stderr != "" {
		t.Fatalf("stderr = %q, want empty", res.stderr)
	}
}

// TestShareReadsStdinVerbatim keeps a trailing newline and a missing one apart.
func TestShareReadsStdinVerbatim(t *testing.T) {
	tests := []struct {
		name  string
		stdin string
	}{
		{"with a trailing newline", "line one\nline two\n"},
		{"without a trailing newline", "no trailing newline"},
		{"unicode", "contraseña: ñandú 🦭"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newTestEnv(t)
			res := e.runOK(tt.stdin, "share", "--server", e.server.URL)
			link := strings.TrimSuffix(res.stdout, "\n")
			if got := e.runOK("", "open", link); got.stdout != tt.stdin {
				t.Fatalf("open printed %q, want %q", got.stdout, tt.stdin)
			}
		})
	}
}

// TestShareViews opens a two-view secret twice, then not at all.
func TestShareViews(t *testing.T) {
	e := newTestEnv(t)
	link := e.share("two views", "--views", "2")
	for i := range 2 {
		if res := e.runOK("", "open", link); res.stdout != "two views" {
			t.Fatalf("open %d printed %q", i+1, res.stdout)
		}
	}
	e.wantsNotFound(e.run("", "open", link), "third open")
}

// TestShareExpiry accepts a duration the server allows and refuses one above
// its cap before reserving anything.
func TestShareExpiry(t *testing.T) {
	e := newTestEnv(t)
	for _, expiry := range []string{"1h", "3d"} {
		if res := e.runOK("", "share", "--server", e.server.URL, "--text", "one hour", "--expiry", expiry); !secretLinkPattern.MatchString(strings.TrimSuffix(res.stdout, "\n")) {
			t.Fatalf("--expiry %s stdout = %q", expiry, res.stdout)
		}
	}

	before := e.server.puts.Load()
	res := e.run("", "share", "--server", e.server.URL, "--text", "too long", "--expiry", "8000h")
	if res.err == nil {
		t.Fatal("share with --expiry 8000h succeeded, but the server caps expiry at 7 days")
	}
	if code := ExitCode(res.err); code != client.ExitUsage {
		t.Fatalf("exit code = %d, want %d", code, client.ExitUsage)
	}
	if !strings.Contains(res.err.Error(), "--expiry") {
		t.Fatalf("error = %v, want it to name --expiry", res.err)
	}
	if e.server.puts.Load() != before {
		t.Fatal("the refused share still uploaded an envelope")
	}

	for _, bad := range []string{"500ms", "1d12h", "0d", "-1d"} {
		before := e.server.puts.Load()
		res := e.run("", "share", "--server", e.server.URL, "--text", "x", "--expiry", bad)
		if res.err == nil || ExitCode(res.err) != client.ExitUsage || !strings.Contains(res.err.Error(), "--expiry") {
			t.Fatalf("share --expiry %s error = %v, want a usage error naming --expiry", bad, res.err)
		}
		if e.server.puts.Load() != before {
			t.Fatalf("refused --expiry %s still uploaded an envelope", bad)
		}
	}
}

// TestShareViewsOutOfRange refuses a view count above the server maximum.
func TestShareViewsOutOfRange(t *testing.T) {
	e := newTestEnv(t)
	before := e.server.puts.Load()
	res := e.run("", "share", "--server", e.server.URL, "--text", "x", "--views", "101")
	if res.err == nil {
		t.Fatal("share with --views 101 succeeded, but the server allows 100")
	}
	if code := ExitCode(res.err); code != client.ExitUsage {
		t.Fatalf("exit code = %d, want %d", code, client.ExitUsage)
	}
	if e.server.puts.Load() != before {
		t.Fatal("the refused share still uploaded an envelope")
	}
}

// TestShareEmptyText refuses a secret that carries nothing.
func TestShareEmptyText(t *testing.T) {
	e := newTestEnv(t)
	for _, stdin := range []string{"", "  \n\t\n"} {
		before := e.server.requests.Load()
		res := e.run(stdin, "share", "--server", e.server.URL)
		if res.err == nil {
			t.Fatalf("share of %q succeeded, want a refusal", stdin)
		}
		if ExitCode(res.err) != client.ExitUsage || !strings.Contains(res.err.Error(), "--text") {
			t.Fatalf("share of %q error = %v, want usage words naming --text", stdin, res.err)
		}
		if e.server.requests.Load() != before {
			t.Fatal("the refused share still called the API")
		}
	}
}

// TestSharePasswordProtectsTheSecret proves a password is asked for on the
// terminal, is mixed into the key, and that a wrong one does not burn.
func TestSharePasswordProtectsTheSecret(t *testing.T) {
	e := newTestEnv(t)
	e.password = "correct horse battery staple"
	link := e.share("password protected", "--password")
	if e.passwordPrompts != 1 {
		t.Fatalf("password prompts after share = %d, want 1", e.passwordPrompts)
	}

	// A wrong password is a wrong read token: the uniform 404, nothing burned.
	e.password = "wrong"
	e.wantsNotFound(e.run("", "open", link), "open with a wrong password")

	// The right password still opens the single view.
	e.password = "correct horse battery staple"
	if res := e.runOK("", "open", link); res.stdout != "password protected" {
		t.Fatalf("open printed %q after a wrong guess", res.stdout)
	}
}

// TestSharePasswordPromptOnlyWhenSet keeps the prompt out of the plain flow.
func TestSharePasswordPromptOnlyWhenSet(t *testing.T) {
	e := newTestEnv(t)
	e.password = "unused"
	link := e.share("no password")
	if res := e.runOK("", "open", link); res.stdout != "no password" {
		t.Fatalf("open printed %q", res.stdout)
	}
	if e.passwordPrompts != 0 {
		t.Fatalf("password prompts = %d, want 0 for a secret without a password", e.passwordPrompts)
	}
}

// TestSharePasswordIsNeverAFlagValue refuses a value on --password and keeps
// it out of the error: arguments are visible in the process list.
func TestSharePasswordIsNeverAFlagValue(t *testing.T) {
	e := newTestEnv(t)
	res := e.run("", "share", "--server", e.server.URL, "--text", "x", "--password=hunter2")
	if res.err == nil {
		t.Fatal("--password=hunter2 succeeded, want a usage error")
	}
	if code := ExitCode(res.err); code != client.ExitUsage {
		t.Fatalf("exit code = %d, want %d", code, client.ExitUsage)
	}
	if strings.Contains(res.stderr, "hunter2") || strings.Contains(res.err.Error(), "hunter2") {
		t.Fatalf("the rejected password value came back in the output: %q %q", res.stderr, res.err)
	}
	if e.passwordPrompts != 0 {
		t.Fatal("the refused command still prompted")
	}
}

// TestShareManageLink prints the manage link on stderr and it works.
func TestShareManageLink(t *testing.T) {
	e := newTestEnv(t)
	res := e.runOK("", "share", "--server", e.server.URL, "--text", "manage me", "--manage")
	link := strings.TrimSuffix(res.stdout, "\n")
	if !secretLinkPattern.MatchString(link) {
		t.Fatalf("stdout = %q, want only the secret link", res.stdout)
	}
	if !strings.Contains(res.stderr, "Manage link") {
		t.Fatalf("stderr = %q, want the manage label", res.stderr)
	}

	var manageLink string
	for _, l := range strings.Split(res.stderr, "\n") {
		if strings.Contains(l, "/manage#1.") {
			manageLink = strings.TrimSpace(l)
		}
	}
	pattern := regexp.MustCompile(`^http://127\.0\.0\.1:\d+/s/[A-Za-z0-9_-]{22}/manage#1\.[A-Za-z0-9_-]{43}$`)
	if !pattern.MatchString(manageLink) {
		t.Fatalf("manage link = %q, want the /manage#1.<token> shape", manageLink)
	}

	// The manage token of the printed link reads the status, so the link is
	// the real one and not a screenshot of it.
	u, err := url.Parse(manageLink)
	if err != nil {
		t.Fatalf("parse the manage link: %v", err)
	}
	id := strings.Split(strings.Trim(u.Path, "/"), "/")[1]
	token := strings.SplitN(manageLink, "#1.", 2)[1]
	if status := e.getStatus("/secrets/"+id+"/status", token); !strings.Contains(status, `"state":"ready"`) {
		t.Fatalf("status = %s, want a ready secret", status)
	}

	// A manage link cannot open the secret.
	open := e.run("", "open", manageLink)
	if !errors.Is(open.err, client.ErrInvalidLink) || !strings.Contains(open.err.Error(), "manage link") {
		t.Fatalf("open of a manage link error = %v", open.err)
	}
}

// TestServerFlagAndEnv checks the resolution order of the server URL.
func TestServerFlagAndEnv(t *testing.T) {
	t.Run("the environment wins over nothing", func(t *testing.T) {
		e := newTestEnv(t)
		e.env[client.EnvServer] = e.server.URL
		res := e.runOK("", "share", "--text", "from the environment")
		link := strings.TrimSuffix(res.stdout, "\n")
		if !secretLinkPattern.MatchString(link) {
			t.Fatalf("stdout = %q", res.stdout)
		}
		if res := e.runOK("", "open", link); res.stdout != "from the environment" {
			t.Fatalf("open printed %q", res.stdout)
		}
	})

	t.Run("the flag wins over the environment", func(t *testing.T) {
		e := newTestEnv(t)
		e.env[client.EnvServer] = "http://127.0.0.1:1"
		if res := e.runOK("", "share", "--server", e.server.URL, "--text", "flag wins"); !secretLinkPattern.MatchString(strings.TrimSuffix(res.stdout, "\n")) {
			t.Fatalf("stdout = %q", res.stdout)
		}
	})

	t.Run("share without a server is a usage error", func(t *testing.T) {
		e := newTestEnv(t)
		res := e.run("", "share", "--text", "nowhere")
		if res.err == nil || ExitCode(res.err) != client.ExitUsage {
			t.Fatalf("error = %v, want a usage error", res.err)
		}
	})
}
