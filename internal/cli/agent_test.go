package cli

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/crstian19/sealbox/internal/client"
)

// The agent contract (README, "Use with AI agents"): every command takes
// --json, prints exactly one object on stdout, and fails with a stable
// error.code and exit status. These tests are the contract: if one of them
// changes, the README table has to change with it.

// decodeJSON reads the one JSON document a --json run printed on stdout.
func (e *testEnv) decodeJSON(res result) map[string]any {
	e.t.Helper()
	dec := json.NewDecoder(strings.NewReader(res.stdout))
	dec.UseNumber()
	var v map[string]any
	if err := dec.Decode(&v); err != nil {
		e.t.Fatalf("stdout is not one JSON object (%v):\n%s", err, res.stdout)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		e.t.Fatalf("stdout carries more than one JSON document:\n%s", res.stdout)
	}
	return v
}

// resultOf returns the "result" object of a successful --json run.
func (e *testEnv) resultOf(res result) map[string]any {
	e.t.Helper()
	v := e.decodeJSON(res)
	if ok, _ := v["ok"].(bool); !ok {
		e.t.Fatalf("ok = %v, want true:\n%s", v["ok"], res.stdout)
	}
	out, ok := v["result"].(map[string]any)
	if !ok {
		e.t.Fatalf("result = %v, want an object:\n%s", v["result"], res.stdout)
	}
	return out
}

// failureOf returns the "error" object of a failed --json run and checks that
// the exit status of the process matches it.
func (e *testEnv) failureOf(res result, wanted string) map[string]any {
	e.t.Helper()
	if res.err == nil {
		e.t.Fatalf("%s succeeded, want the %s error", wanted, wanted)
	}
	v := e.decodeJSON(res)
	if ok, _ := v["ok"].(bool); ok {
		e.t.Fatalf("ok = true on a failure:\n%s", res.stdout)
	}
	fail, ok := v["error"].(map[string]any)
	if !ok {
		e.t.Fatalf("error = %v, want an object:\n%s", v["error"], res.stdout)
	}
	for _, field := range []string{"code", "exit", "message"} {
		if _, ok := fail[field]; !ok {
			e.t.Fatalf("error object has no %q:\n%s", field, res.stdout)
		}
	}
	if got := fail["code"]; got != wanted {
		e.t.Fatalf("error.code = %v, want %q:\n%s", got, wanted, res.stdout)
	}
	exit, err := fail["exit"].(json.Number).Int64()
	if err != nil {
		e.t.Fatalf("error.exit = %v, want a number", fail["exit"])
	}
	if code := ExitCode(res.err); int64(code) != exit {
		e.t.Fatalf("process exits %d, error.exit says %d", code, exit)
	}
	if res.stderr != "" {
		e.t.Fatalf("stderr = %q, want nothing in JSON mode", res.stderr)
	}
	return fail
}

// TestJSONResultPerCommand pins the result shape of every command: with --json,
// one object, ok true, and the documented keys with the right types.
func TestJSONResultPerCommand(t *testing.T) {
	tests := []struct {
		name string
		// run performs the call (it may prepare one) and returns what the
		// last command printed.
		run func(t *testing.T, e *testEnv) result
		// check inspects the decoded result.
		check func(t *testing.T, out map[string]any)
	}{
		{
			name: "share",
			run: func(t *testing.T, e *testEnv) result {
				t.Helper()
				return e.runOK("", "share", "--server", e.server.URL, "--text", "json please", "--json")
			},
			check: func(t *testing.T, out map[string]any) {
				t.Helper()
				if link, _ := out["link"].(string); !secretLinkPattern.MatchString(link) {
					t.Fatalf("result.link = %q", out["link"])
				}
				if _, ok := out["manage_link"]; ok {
					t.Fatal("result carries a manage link without --manage")
				}
				if views, _ := out["views"].(json.Number).Int64(); views != 1 {
					t.Fatalf("result.views = %v, want the server default 1", out["views"])
				}
				assertFutureTime(t, out, "expires_at")
			},
		},
		{
			name: "share with a manage link",
			run: func(t *testing.T, e *testEnv) result {
				t.Helper()
				return e.runOK("", "share", "--server", e.server.URL, "--text", "manage me",
					"--json", "--manage", "--views", "2")
			},
			check: func(t *testing.T, out map[string]any) {
				t.Helper()
				if manage, _ := out["manage_link"].(string); !strings.Contains(manage, "/manage#1.") {
					t.Fatalf("result.manage_link = %q", out["manage_link"])
				}
				if views, _ := out["views"].(json.Number).Int64(); views != 2 {
					t.Fatalf("result.views = %v, want 2", out["views"])
				}
			},
		},
		{
			name: "status",
			run: func(t *testing.T, e *testEnv) result {
				t.Helper()
				shared := e.runOK("", "share", "--server", e.server.URL, "--text", "status me",
					"--json", "--manage", "--views", "2")
				manage, _ := e.resultOf(shared)["manage_link"].(string)
				return e.runOK("", "status", manage, "--json")
			},
			check: func(t *testing.T, out map[string]any) {
				t.Helper()
				if out["state"] != "ready" {
					t.Fatalf("result.state = %v, want ready", out["state"])
				}
				if left, _ := out["views_left"].(json.Number).Int64(); left != 2 {
					t.Fatalf("result.views_left = %v, want 2", out["views_left"])
				}
				if total, _ := out["views_total"].(json.Number).Int64(); total != 2 {
					t.Fatalf("result.views_total = %v, want 2", out["views_total"])
				}
				for _, field := range []string{"created_at", "expires_at"} {
					if _, err := time.Parse(time.RFC3339, out[field].(string)); err != nil {
						t.Fatalf("result.%s = %v (%v)", field, out[field], err)
					}
				}
				if _, ok := out["text"]; ok {
					t.Fatal("status returned secret content")
				}
			},
		},
		{
			name: "burn",
			run: func(t *testing.T, e *testEnv) result {
				t.Helper()
				shared := e.runOK("", "share", "--server", e.server.URL, "--text", "burn me",
					"--json", "--manage")
				manage, _ := e.resultOf(shared)["manage_link"].(string)
				return e.runOK("", "burn", manage, "--json")
			},
			check: func(t *testing.T, out map[string]any) {
				t.Helper()
				if out["burned"] != true {
					t.Fatalf("result.burned = %v, want true", out["burned"])
				}
				if out["already_read"] != false {
					t.Fatalf("result.already_read = %v, want false", out["already_read"])
				}
			},
		},
		{
			name: "open",
			run: func(t *testing.T, e *testEnv) result {
				t.Helper()
				link := e.share("opened by an agent", "--views", "2")
				return e.runOK("", "open", link, "--json")
			},
			check: func(t *testing.T, out map[string]any) {
				t.Helper()
				if out["text"] != "opened by an agent" {
					t.Fatalf("result.text = %v", out["text"])
				}
				if left, _ := out["views_left"].(json.Number).Int64(); left != 1 {
					t.Fatalf("result.views_left = %v, want 1", out["views_left"])
				}
			},
		},
		{
			name: "request",
			run: func(t *testing.T, e *testEnv) result {
				t.Helper()
				return e.runOK("", "request", "--server", e.server.URL, "--json")
			},
			check: func(t *testing.T, out map[string]any) {
				t.Helper()
				if public, _ := out["public_link"].(string); !publicRequestPattern.MatchString(public) {
					t.Fatalf("result.public_link = %q", out["public_link"])
				}
				if private, _ := out["private_link"].(string); !privateRequestPattern.MatchString(private) {
					t.Fatalf("result.private_link = %q", out["private_link"])
				}
				assertFutureTime(t, out, "expires_at")
			},
		},
		{
			name: "respond",
			run: func(t *testing.T, e *testEnv) result {
				t.Helper()
				public, _, _ := e.requestLinks()
				return e.runOK("", "respond", public, "--text", "the answer is 42", "--json")
			},
			check: func(t *testing.T, out map[string]any) {
				t.Helper()
				if out["sent"] != true {
					t.Fatalf("result.sent = %v, want true", out["sent"])
				}
			},
		},
		{
			name: "answer",
			run: func(t *testing.T, e *testEnv) result {
				t.Helper()
				public, private, _ := e.requestLinks()
				e.runOK("", "respond", public, "--text", "the answer is 42")
				return e.runOK("", "answer", private, "--json")
			},
			check: func(t *testing.T, out map[string]any) {
				t.Helper()
				if out["text"] != "the answer is 42" {
					t.Fatalf("result.text = %v", out["text"])
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newTestEnv(t)
			res := tt.run(t, e)
			tt.check(t, e.resultOf(res))
			if res.stderr != "" {
				t.Fatalf("stderr = %q, want nothing in JSON mode", res.stderr)
			}
		})
	}
}

// assertFutureTime checks a field of the result is an RFC 3339 time in the
// future.
func assertFutureTime(t *testing.T, out map[string]any, field string) {
	t.Helper()
	text, _ := out[field].(string)
	when, err := time.Parse(time.RFC3339, text)
	if err != nil || time.Until(when) <= 0 {
		t.Fatalf("result.%s = %q (%v), want a future RFC 3339 time", field, text, err)
	}
}

// TestJSONFlagSpellings accepts every way pflag spells a boolean.
func TestJSONFlagSpellings(t *testing.T) {
	for _, spelling := range []string{"--json", "--json=1", "--json=True", "--json=true"} {
		t.Run(spelling, func(t *testing.T) {
			e := newTestEnv(t)
			res := e.runOK("", "share", "--server", e.server.URL, "--text", "x", spelling)
			e.resultOf(res)
		})
	}
	t.Run("--json=0 is the text form", func(t *testing.T) {
		e := newTestEnv(t)
		res := e.runOK("", "share", "--server", e.server.URL, "--text", "x", "--json=0")
		if !secretLinkPattern.MatchString(strings.TrimSuffix(res.stdout, "\n")) {
			t.Fatalf("stdout = %q, want the plain link", res.stdout)
		}
	})
}

// TestJSONErrorKinds pins the code, the exit status and the message of every
// failure an agent can meet, through the real binary contract.
func TestJSONErrorKinds(t *testing.T) {
	tests := []struct {
		name string
		// env builds the environment; nil is a fresh real server.
		env func(t *testing.T) *testEnv
		// stdin is what the command reads.
		stdin string
		// args builds the command line.
		args func(e *testEnv) []string
		// want is the error code of the contract.
		want client.Code
		// message is a substring the message must have, if any.
		message string
	}{
		{
			name: "usage: bad flag value",
			args: func(e *testEnv) []string {
				return []string{"share", "--server", e.server.URL, "--text", "x", "--json", "--views=-1"}
			},
			want: client.CodeUsage,
		},
		{
			name:  "usage: empty secret",
			stdin: "   \n",
			args: func(e *testEnv) []string {
				return []string{"share", "--server", e.server.URL, "--json"}
			},
			want:    client.CodeUsage,
			message: "empty",
		},
		{
			name: "usage: unknown flag",
			args: func(*testEnv) []string {
				return []string{"share", "--json", "--frobnicate"}
			},
			want: client.CodeUsage,
		},
		{
			name: "usage: no subcommand",
			args: func(*testEnv) []string { return []string{"--json"} },
			want: client.CodeUsage,
		},
		{
			name: "usage: unknown subcommand",
			args: func(*testEnv) []string { return []string{"frobnicate", "--json"} },
			want: client.CodeUsage,
		},
		{
			name: "invalid_link",
			args: func(*testEnv) []string { return []string{"open", "not a link", "--json"} },
			want: client.CodeInvalidLink,
		},
		{
			name: "not_found",
			args: func(e *testEnv) []string {
				link := e.share("once")
				e.runOK("", "open", link)
				return []string{"open", link, "--json"}
			},
			want:    client.CodeNotFound,
			message: "not found",
		},
		{
			name: "login_required",
			env: func(t *testing.T) *testEnv {
				return stubServer(t, func(w http.ResponseWriter, _ *http.Request) {
					w.Header().Set("Content-Type", "application/problem+json")
					w.WriteHeader(http.StatusUnauthorized)
					_, _ = io.WriteString(w, `{"status":401,"title":"Unauthorized","detail":"sign in first"}`)
				})
			},
			args: func(e *testEnv) []string {
				return []string{"share", "--server", e.server.URL, "--text", "x", "--json"}
			},
			want: client.CodeLoginRequired,
		},
		{
			name: "plain_http",
			args: func(*testEnv) []string {
				return []string{"open", "http://sealbox.example/s/" + zerosID() + "#1." + b64u(make([]byte, 32)), "--json"}
			},
			want:    client.CodePlainHTTP,
			message: "plain HTTP",
		},
		{
			name:  "key_mismatch",
			stdin: "the answer",
			args: func(e *testEnv) []string {
				public, _, _ := e.requestLinks()
				return []string{"respond", tamperHPK(t, public), "--json"}
			},
			want: client.CodeKeyMismatch,
		},
		{
			name: "rate_limited",
			env: func(t *testing.T) *testEnv {
				return stubServer(t, func(w http.ResponseWriter, _ *http.Request) {
					w.Header().Set("Retry-After", "30")
					w.WriteHeader(http.StatusTooManyRequests)
				})
			},
			args: func(e *testEnv) []string {
				return []string{"share", "--server", e.server.URL, "--text", "x", "--json"}
			},
			want: client.CodeRateLimited,
		},
		{
			name: "no_prompt",
			args: func(e *testEnv) []string {
				return []string{"share", "--server", e.server.URL, "--text", "x", "--password", "--json"}
			},
			want:    client.CodeNoPrompt,
			message: "--password-file",
		},
		{
			name: "refused: file attachments",
			env: func(t *testing.T) *testEnv {
				return stubServer(t, func(w http.ResponseWriter, r *http.Request) {
					if strings.HasSuffix(r.URL.Path, "/meta") {
						w.Header().Set("Content-Type", "application/json")
						_, _ = io.WriteString(w, `{"kdf":null,"expires_at":"2030-01-01T00:00:00Z","views_left":1,`+
							`"files":[{"padded_size":1024}]}`)
						return
					}
					w.WriteHeader(http.StatusNotFound)
				})
			},
			args: func(e *testEnv) []string {
				return []string{"open", e.server.URL + "/s/" + zerosID() + "#1." + b64u(make([]byte, 32)), "--json"}
			},
			want: client.CodeRefused,
		},
		{
			name: "unreachable",
			args: func(*testEnv) []string {
				return []string{"open", "http://127.0.0.1:1/s/" + zerosID() + "#1." + b64u(make([]byte, 32)), "--json"}
			},
			want: client.CodeUnreachable,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var e *testEnv
			if tt.env != nil {
				e = tt.env(t)
			} else {
				e = newTestEnv(t)
			}
			res := e.run(tt.stdin, tt.args(e)...)
			fail := e.failureOf(res, string(tt.want))
			if tt.message != "" {
				if msg, _ := fail["message"].(string); !strings.Contains(msg, tt.message) {
					t.Fatalf("message = %q, want it to contain %q", msg, tt.message)
				}
			}
			if tt.want == client.CodeRateLimited {
				if wait, err := fail["retry_after"].(json.Number).Int64(); err != nil || wait != 30 {
					t.Fatalf("retry_after = %v, want 30", fail["retry_after"])
				}
			}
			if e.passwordPrompts != 0 {
				t.Fatal("a failure in JSON mode prompted for a password")
			}
		})
	}
}

// tamperHPK flips one bit of the H(pk) of a public request link, so the key the
// server returns cannot match it.
func tamperHPK(t *testing.T, public string) string {
	t.Helper()
	base, fragment, ok := strings.Cut(public, "#")
	if !ok {
		t.Fatalf("the public link has no fragment: %q", public)
	}
	parts := strings.SplitN(fragment, ".", 3)
	if len(parts) != 3 {
		t.Fatalf("the public fragment = %q", fragment)
	}
	hpk, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		t.Fatalf("decode H(pk): %v", err)
	}
	hpk[0] ^= 0xff
	return base + "#2." + b64u(hpk) + "." + parts[2]
}

// TestJSONIsNotHTMLEscaped keeps secret text readable: an agent that gets
// "\u003cscript\u003e" back cannot tell what the secret was.
func TestJSONIsNotHTMLEscaped(t *testing.T) {
	e := newTestEnv(t)
	text := `<script>alert("&")</script>`
	link := e.share(text)
	res := e.runOK("", "open", link, "--json")
	if !strings.Contains(res.stdout, "<script>") || !strings.Contains(res.stdout, "&") {
		t.Fatalf("stdout = %s, want the raw text", res.stdout)
	}
	if out := e.resultOf(res); out["text"] != text {
		t.Fatalf("result.text = %q, want %q", out["text"], text)
	}
}

// TestPasswordFile keeps passwords out of argv and the environment: a file only
// its owner can read, or a terminal prompt, nothing else.
func TestPasswordFile(t *testing.T) {
	e := newTestEnv(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "pw")
	if err := os.WriteFile(path, []byte("correct horse\n"), 0o600); err != nil {
		t.Fatalf("write the password file: %v", err)
	}

	// Protect with the file, then open with the file: no prompt at all.
	link := e.share("file protected", "--password-file", path)
	if e.passwordPrompts != 0 {
		t.Fatal("--password-file still prompted")
	}
	res := e.runOK("", "open", link, "--password-file", path, "--json")
	if out := e.resultOf(res); out["text"] != "file protected" {
		t.Fatalf("result.text = %q", out["text"])
	}

	// A file group or others can read is refused, before anything is reserved.
	unsafe := filepath.Join(dir, "unsafe")
	if err := os.WriteFile(unsafe, []byte("pw\n"), 0o644); err != nil { //nolint:gosec // the test needs a file others can read
		t.Fatalf("write the unsafe password file: %v", err)
	}
	before := e.server.requests.Load()
	fail := e.failureOf(e.run("", "share", "--server", e.server.URL, "--text", "x", "--password-file", unsafe, "--json"), "usage")
	if !strings.Contains(fail["message"].(string), "chmod 600") {
		t.Fatalf("message = %q, want it to name the fix", fail["message"])
	}
	if e.server.requests.Load() != before {
		t.Fatal("a refused password file still called the API")
	}

	// A missing file and a directory are refused the same way.
	for _, bad := range []string{filepath.Join(dir, "missing"), dir} {
		res := e.run("", "share", "--server", e.server.URL, "--text", "x", "--password-file", bad, "--json")
		e.failureOf(res, "usage")
	}
}

// TestTextFile takes the secret from a file too, and refuses two sources at
// once.
func TestTextFile(t *testing.T) {
	e := newTestEnv(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "secret.txt")
	if err := os.WriteFile(path, []byte("from a file\nsecond line"), 0o600); err != nil {
		t.Fatalf("write the secret file: %v", err)
	}

	res := e.runOK("", "share", "--server", e.server.URL, "--text-file", path, "--json")
	link, _ := e.resultOf(res)["link"].(string)
	if res := e.runOK("", "open", link); res.stdout != "from a file\nsecond line" {
		t.Fatalf("open printed %q", res.stdout)
	}

	e.failureOf(e.run("", "share", "--server", e.server.URL, "--text", "one", "--text-file", path, "--json"), "usage")

	public, private, _ := e.requestLinks()
	if res := e.runOK("", "respond", public, "--text-file", path, "--json"); e.resultOf(res)["sent"] != true {
		t.Fatal("respond from --text-file failed")
	}
	if res := e.runOK("", "answer", private); res.stdout != "from a file\nsecond line" {
		t.Fatalf("answer printed %q", res.stdout)
	}
}

// TestEveryCommandHasAnAgentExample keeps the help texts useful to the model
// that reads them: a description and one example per command.
func TestEveryCommandHasAnAgentExample(t *testing.T) {
	a := newApp(Options{})
	root := a.rootCmd()
	for _, cmd := range root.Commands() {
		if cmd.Name() == "help" || cmd.Name() == "completion" || cmd.Name() == "man" {
			continue
		}
		if strings.TrimSpace(cmd.Long) == "" {
			t.Errorf("%s has no long description", cmd.CommandPath())
		}
		if strings.TrimSpace(cmd.Example) == "" {
			t.Errorf("%s has no example", cmd.CommandPath())
		}
		if !strings.Contains(cmd.Example, "sealbox-cli "+cmd.Name()) {
			t.Errorf("%s: the example does not use the command itself: %q", cmd.CommandPath(), cmd.Example)
		}
	}
}

// TestNoInteractiveConfirmation keeps every command non-interactive: only
// share and open may ask for anything, and only for a password.
func TestNoInteractiveConfirmation(t *testing.T) {
	e := newTestEnv(t)
	e.password = "unused"
	// A request, a respond and an answer never prompt.
	public, private, _ := e.requestLinks()
	e.runOK("", "respond", public, "--text", "x")
	e.runOK("", "answer", private)
	if e.passwordPrompts != 0 {
		t.Fatalf("password prompts = %d, want none", e.passwordPrompts)
	}
}
