package cli

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/crstian19/sealbox/internal/client"
)

// shareManage creates a secret and returns its secret link and manage link.
func (e *testEnv) shareManage(text string, extra ...string) (link, manage string) {
	e.t.Helper()
	args := append([]string{"share", "--server", e.server.URL, "--text", text, "--json", "--manage"}, extra...)
	res := e.runOK("", args...)
	out := e.resultOf(res)
	link, _ = out["link"].(string)
	manage, _ = out["manage_link"].(string)
	if link == "" || manage == "" {
		e.t.Fatalf("share --manage returned link %q and manage %q", link, manage)
	}
	return link, manage
}

// TestStatusAndBurnHumanOutput covers the text form of both manage commands:
// status prints labels on stdout, burn confirms on stderr and burns the
// secret.
func TestStatusAndBurnHumanOutput(t *testing.T) {
	e := newTestEnv(t)
	link, manage := e.shareManage("manage me", "--views", "2")

	status := e.runOK("", "status", manage)
	for _, want := range []string{"state: ready", "views_left: 2", "views_total: 2", "created_at: ", "expires_at: "} {
		if !strings.Contains(status.stdout, want) {
			t.Fatalf("status stdout = %q, want %q", status.stdout, want)
		}
	}
	if status.stderr != "" {
		t.Fatalf("status stderr = %q, want empty", status.stderr)
	}

	burn := e.runOK("", "burn", manage)
	if burn.stdout != "" {
		t.Fatalf("burn stdout = %q, want empty", burn.stdout)
	}
	if !strings.Contains(burn.stderr, "burned") {
		t.Fatalf("burn stderr = %q, want a confirmation", burn.stderr)
	}
	if strings.Contains(burn.stderr, "already been read") {
		t.Fatalf("burn stderr = %q, want no read warning for an unread secret", burn.stderr)
	}

	status = e.runOK("", "status", manage)
	if !strings.Contains(status.stdout, "state: burned") || !strings.Contains(status.stdout, "burned_at: ") {
		t.Fatalf("status after burn = %q, want burned and burned_at", status.stdout)
	}
	e.wantsNotFound(e.run("", "open", link), "open after burn")
}

// TestStatusAndBurnJSON pins the JSON contract of status and burn, including
// the burned_at field after a burn.
func TestStatusAndBurnJSON(t *testing.T) {
	e := newTestEnv(t)
	_, manage := e.shareManage("json manage")

	status := e.runOK("", "status", manage, "--json")
	out := e.resultOf(status)
	if out["state"] != "ready" {
		t.Fatalf("result.state = %v, want ready", out["state"])
	}
	if _, ok := out["first_read_at"]; ok {
		t.Fatalf("result has first_read_at while unread: %v", out)
	}
	if _, ok := out["burned_at"]; ok {
		t.Fatalf("result has burned_at while not burned: %v", out)
	}

	burn := e.runOK("", "burn", manage, "--json")
	if out := e.resultOf(burn); out["burned"] != true || out["already_read"] != false {
		t.Fatalf("result = %v, want burned true and already_read false", out)
	}

	out = e.resultOf(e.runOK("", "status", manage, "--json"))
	if out["state"] != "burned" {
		t.Fatalf("state after burn = %v, want burned", out["state"])
	}
	if text, _ := out["burned_at"].(string); text == "" {
		t.Fatal("status after burn has no burned_at")
	} else if _, err := time.Parse(time.RFC3339, text); err != nil {
		t.Fatalf("burned_at = %q (%v)", text, err)
	}
}

// TestManageCommandsRefuseWrongLinks keeps invalid links and links of another
// host from reaching the server.
func TestManageCommandsRefuseWrongLinks(t *testing.T) {
	e := newTestEnv(t)
	for _, command := range []string{"status", "burn"} {
		t.Run(command+"/invalid link", func(t *testing.T) {
			before := e.server.requests.Load()
			res := e.run("", command, "not a link")
			if res.err == nil || ExitCode(res.err) != client.ExitUsage {
				t.Fatalf("error = %v, want invalid_link usage", res.err)
			}
			if e.server.requests.Load() != before {
				t.Fatal("an invalid manage link still called the API")
			}
		})
		t.Run(command+"/wrong host", func(t *testing.T) {
			link := "https://other.example/s/" + zerosID() + "/manage#1." + b64u(make([]byte, 32))
			res := e.run("", command, "--server", e.server.URL, link, "--json")
			fail := e.failureOf(res, string(client.CodeWrongHost))
			if exit, _ := fail["exit"].(json.Number).Int64(); exit != int64(client.ExitRefused) {
				t.Fatalf("exit = %v, want %d", fail["exit"], client.ExitRefused)
			}
		})
	}
}

// TestManageCommandsUniformNotFound keeps status and burn on the same
// not_found code and message as every other 404.
func TestManageCommandsUniformNotFound(t *testing.T) {
	e := newTestEnv(t)
	unknown := e.server.URL + "/s/" + zerosID() + "/manage#1." + b64u(make([]byte, 32))
	for _, command := range []string{"status", "burn"} {
		t.Run(command, func(t *testing.T) {
			res := e.run("", command, unknown, "--json")
			fail := e.failureOf(res, string(client.CodeNotFound))
			if exit, _ := fail["exit"].(json.Number).Int64(); exit != int64(client.ExitNotFound) {
				t.Fatalf("exit = %v, want %d", fail["exit"], client.ExitNotFound)
			}
		})
	}
}

// TestBurnReportsAlreadyRead covers both ways a secret can have been read
// before it is burned: a partial read with views left (state burned with a
// first_read_at) and the last read (state read). The human form warns on
// stderr and the JSON form carries already_read.
func TestBurnReportsAlreadyRead(t *testing.T) {
	tests := []struct {
		name  string
		views string
	}{
		{name: "partial read with views left", views: "2"},
		{name: "last read", views: "1"},
	}
	for _, tt := range tests {
		t.Run(tt.name+"/human", func(t *testing.T) {
			e := newTestEnv(t)
			link, manage := e.shareManage("was read", "--views", tt.views)
			e.runOK("", "open", link)
			burn := e.runOK("", "burn", manage)
			if burn.stdout != "" {
				t.Fatalf("burn stdout = %q, want empty", burn.stdout)
			}
			if !strings.Contains(burn.stderr, "Secret burned.") {
				t.Fatalf("burn stderr = %q, want the confirmation", burn.stderr)
			}
			if !strings.Contains(burn.stderr, "already been read") {
				t.Fatalf("burn stderr = %q, want the already-read warning", burn.stderr)
			}
		})
		t.Run(tt.name+"/json", func(t *testing.T) {
			e := newTestEnv(t)
			link, manage := e.shareManage("was read", "--views", tt.views)
			e.runOK("", "open", link)
			burn := e.runOK("", "burn", manage, "--json")
			out := e.resultOf(burn)
			if out["burned"] != true || out["already_read"] != true {
				t.Fatalf("result = %v, want burned true and already_read true", out)
			}
			if burn.stderr != "" {
				t.Fatalf("burn stderr = %q, want empty in JSON mode", burn.stderr)
			}
		})
	}
}
