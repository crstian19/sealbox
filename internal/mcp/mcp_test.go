package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/crstian19/sealbox/internal/client"
	"github.com/crstian19/sealbox/internal/client/clienttest"
	"github.com/crstian19/sealbox/internal/secret"
)

// The tests drive the server the way a client does: over the SDK's in-memory
// transport, against the real API (clienttest mounts the real handlers with the
// in-memory stores). Nothing here trusts a stub.

// session is one connected client of the MCP server, plus the sealbox client
// the server was built with.
type session struct {
	t  *testing.T
	cs *sdkmcp.ClientSession
	// api is the client the server talks to the sealbox API with.
	api *client.Client
}

// connect starts the real API, builds the MCP server and connects a client.
func connect(t *testing.T, allowRead bool) *session {
	t.Helper()
	return connectFiles(t, allowRead, "")
}

// connectFiles is connect with an optional files directory.
func connectFiles(t *testing.T, allowRead bool, filesDir string) *session {
	t.Helper()
	ts := httptest.NewServer(clienttest.NewFilesHandler(t.TempDir(),
		secret.Config{MaxFiles: 10, MaxFileBytes: 8 << 20, MaxUploadBytes: 16 << 20}))
	t.Cleanup(ts.Close)
	api, err := client.New(ts.URL, nil)
	if err != nil {
		t.Fatalf("new client: %v", err)
	}

	serverTransport, clientTransport := sdkmcp.NewInMemoryTransports()
	ctx := context.Background()
	srv, err := New(Config{Client: api, AllowRead: allowRead, FilesDir: filesDir, Version: "test"})
	if err != nil {
		t.Fatalf("new server: %v", err)
	}
	serverSession, err := srv.Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatalf("connect the server: %v", err)
	}
	t.Cleanup(func() { _ = serverSession.Close() })

	cs, err := sdkmcp.NewClient(&sdkmcp.Implementation{Name: "client", Version: "test"}, nil).
		Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatalf("connect the client: %v", err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return &session{t: t, cs: cs, api: api}
}

// tools lists the tools the server advertises.
func (s *session) tools() map[string]*sdkmcp.Tool {
	s.t.Helper()
	out := map[string]*sdkmcp.Tool{}
	for tool, err := range s.cs.Tools(context.Background(), nil) {
		if err != nil {
			s.t.Fatalf("list tools: %v", err)
		}
		out[tool.Name] = tool
	}
	return out
}

// call invokes a tool and decodes the JSON payload of its result, whether it
// is a success (structured output) or an error (the contract error object).
func (s *session) call(name string, args map[string]any) (map[string]any, bool) {
	s.t.Helper()
	res, err := s.cs.CallTool(context.Background(), &sdkmcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		s.t.Fatalf("%s: %v", name, err)
	}
	if len(res.Content) == 0 {
		s.t.Fatalf("%s returned no content", name)
	}
	text, ok := res.Content[0].(*sdkmcp.TextContent)
	if !ok {
		s.t.Fatalf("%s returned %T, want text", name, res.Content[0])
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(text.Text), &out); err != nil {
		s.t.Fatalf("%s returned %q, which is not one JSON object: %v", name, text.Text, err)
	}
	return out, res.IsError
}

// ok calls a tool and fails the test if the tool reported an error.
func (s *session) ok(name string, args map[string]any) map[string]any {
	s.t.Helper()
	out, isErr := s.call(name, args)
	if isErr {
		s.t.Fatalf("%s failed: %v", name, out)
	}
	return out
}

// fails calls a tool and checks the contract code of its error, plus the exit
// status that code carries on the CLI.
func (s *session) fails(name string, args map[string]any, want client.Code) map[string]any {
	s.t.Helper()
	out, isErr := s.call(name, args)
	if !isErr {
		s.t.Fatalf("%s succeeded, want the %s error: %v", name, want, out)
	}
	if got := out["code"]; got != string(want) {
		s.t.Fatalf("%s error.code = %v, want %q (%v)", name, got, want, out)
	}
	exit, ok := out["exit"].(float64)
	if !ok || int(exit) != exitForCode(want) {
		s.t.Fatalf("%s error.exit = %v, want %d", name, out["exit"], exitForCode(want))
	}
	if msg, _ := out["message"].(string); msg == "" {
		s.t.Fatalf("%s error has no message: %v", name, out)
	}
	return out
}

// exitForCode asks the client package what status a code maps to, so the test
// cannot drift from the CLI contract.
func exitForCode(code client.Code) int {
	_, exit := client.Classify(client.Errorf(code, "probe"))
	return exit
}

// TestToolAnnotations pins the title and every annotation hint of every tool,
// so a new tool has to choose them and an existing one cannot drift.
func TestToolAnnotations(t *testing.T) {
	type want struct {
		title       string
		readOnly    bool
		idempotent  bool
		destructive bool
		openWorld   bool
	}
	wantTools := map[string]want{
		"share_secret":    {"Share a secret", false, false, false, true},
		"create_request":  {"Create a request", false, false, false, true},
		"respond_request": {"Respond to a request", false, false, false, true},
		"secret_status":   {"Read secret status", true, true, false, true},
		"burn_secret":     {"Burn a secret", false, true, true, true},
		"open_secret":     {"Open a secret", false, false, true, true},
		"read_answer":     {"Read an answer", false, false, true, true},
		"save_answer":     {"Save an answer", false, false, true, true},
		"save_secret":     {"Save a secret", false, false, true, true},
	}
	s := connectFiles(t, true, t.TempDir())
	have := s.tools()
	if len(have) != len(wantTools) {
		t.Fatalf("tools = %v, want %v", keys(have), len(wantTools))
	}
	for name, w := range wantTools {
		tool, ok := have[name]
		if !ok {
			t.Fatalf("tool %q is missing: %v", name, keys(have))
		}
		if tool.Title != w.title {
			t.Errorf("%s title = %q, want %q", name, tool.Title, w.title)
		}
		if strings.TrimSpace(tool.Description) == "" {
			t.Errorf("%s has no description", name)
		}
		ann := tool.Annotations
		if ann == nil {
			t.Fatalf("%s has no annotations", name)
		}
		if ann.Title != w.title {
			t.Errorf("%s annotations.title = %q, want %q", name, ann.Title, w.title)
		}
		if ann.ReadOnlyHint != w.readOnly {
			t.Errorf("%s readOnlyHint = %v, want %v", name, ann.ReadOnlyHint, w.readOnly)
		}
		if ann.IdempotentHint != w.idempotent {
			t.Errorf("%s idempotentHint = %v, want %v", name, ann.IdempotentHint, w.idempotent)
		}
		if ann.DestructiveHint == nil || *ann.DestructiveHint != w.destructive {
			t.Errorf("%s destructiveHint = %v, want %v", name, ann.DestructiveHint, w.destructive)
		}
		if ann.OpenWorldHint == nil || *ann.OpenWorldHint != w.openWorld {
			t.Errorf("%s openWorldHint = %v, want %v", name, ann.OpenWorldHint, w.openWorld)
		}
	}
}

// TestReadToolsAreOffByDefault is the safety property of the server: without
// --allow-read nothing can put a secret in the model's context.
func TestReadToolsAreOffByDefault(t *testing.T) {
	readTools := []string{"open_secret", "read_answer"}
	writeTools := []string{"share_secret", "create_request", "respond_request", "secret_status", "burn_secret"}

	t.Run("without --allow-read", func(t *testing.T) {
		s := connect(t, false)
		have := s.tools()
		for _, name := range writeTools {
			if _, ok := have[name]; !ok {
				t.Fatalf("tool %q is missing: %v", name, keys(have))
			}
			if have[name].Description == "" {
				t.Fatalf("tool %q has no description for the model", name)
			}
		}
		for _, name := range readTools {
			if _, ok := have[name]; ok {
				t.Fatalf("read tool %q is registered without --allow-read", name)
			}
		}
		if len(have) != len(writeTools) {
			t.Fatalf("tools = %v, want %v", keys(have), writeTools)
		}
	})

	t.Run("with --allow-read", func(t *testing.T) {
		s := connect(t, true)
		have := s.tools()
		for _, name := range append(append([]string{}, writeTools...), readTools...) {
			tool, ok := have[name]
			if !ok {
				t.Fatalf("tool %q is missing with --allow-read: %v", name, keys(have))
			}
			if tool.InputSchema == nil || tool.OutputSchema == nil {
				t.Fatalf("tool %q has no input or output schema", name)
			}
			if !strings.Contains(tool.Description, "secret") && !strings.Contains(tool.Description, "answer") {
				t.Fatalf("tool %q does not describe what it does: %q", name, tool.Description)
			}
		}
		// The read tools have to warn that reading puts the content in the
		// model's context and burns a view.
		for _, name := range readTools {
			if !strings.Contains(have[name].Description, "logs") {
				t.Fatalf("read tool %q does not warn about the model context: %q", name, have[name].Description)
			}
		}
	})

	t.Run("read tools are not callable without --allow-read", func(t *testing.T) {
		s := connect(t, false)
		if _, err := s.cs.CallTool(context.Background(), &sdkmcp.CallToolParams{
			Name: "open_secret", Arguments: map[string]any{"link": "https://sealbox.example/s/x#1.y"},
		}); err == nil {
			t.Fatal("open_secret answered without --allow-read")
		}
	})
}

// TestShareOpenStatus walks a secret through the read tools.
func TestShareOpenStatus(t *testing.T) {
	s := connect(t, true)

	shared := s.ok("share_secret", map[string]any{"text": "the launch code", "views": 2})
	link, _ := shared["link"].(string)
	manage, _ := shared["manage_link"].(string)
	if !strings.HasPrefix(link, s.api.Server()+"/s/") || !strings.Contains(link, "#1.") {
		t.Fatalf("link = %q", link)
	}
	if !strings.Contains(manage, "/manage#1.") {
		t.Fatalf("manage_link = %q", manage)
	}
	if views, _ := shared["views"].(float64); views != 2 {
		t.Fatalf("views = %v, want 2", shared["views"])
	}
	if expires, _ := shared["expires_at"].(string); expires == "" {
		t.Fatal("share_secret returned no expiry")
	}

	status := s.ok("secret_status", map[string]any{"manage_link": manage})
	if status["state"] != "ready" {
		t.Fatalf("state = %v, want ready", status["state"])
	}
	if _, ok := status["text"]; ok {
		t.Fatal("secret_status returned secret content")
	}

	opened := s.ok("open_secret", map[string]any{"link": link})
	if opened["text"] != "the launch code" {
		t.Fatalf("text = %v", opened["text"])
	}
	if left, _ := opened["views_left"].(float64); left != 1 {
		t.Fatalf("views_left = %v, want 1", opened["views_left"])
	}

	// The second view works, the third is the uniform not found.
	if out := s.ok("open_secret", map[string]any{"link": link}); out["text"] != "the launch code" {
		t.Fatalf("second open = %v", out)
	}
	s.fails("open_secret", map[string]any{"link": link}, client.CodeNotFound)

	status = s.ok("secret_status", map[string]any{"manage_link": manage})
	if status["state"] != "read" || status["first_read_at"] == "" {
		t.Fatalf("status after reading = %v, want read with a first_read_at", status)
	}
}

// TestBurnSecret burns a secret with its manage link and keeps the uniform not
// found for a wrong token.
func TestBurnSecret(t *testing.T) {
	s := connect(t, true)

	shared := s.ok("share_secret", map[string]any{"text": "burn me", "views": 2})
	link, _ := shared["link"].(string)
	manage, _ := shared["manage_link"].(string)

	if out := s.ok("burn_secret", map[string]any{"manage_link": manage}); out["burned"] != true || out["already_read"] != false {
		t.Fatalf("burn result = %v, want burned true and already_read false", out)
	}
	status := s.ok("secret_status", map[string]any{"manage_link": manage})
	if status["state"] != "burned" || status["burned_at"] == "" {
		t.Fatalf("status after burn = %v, want burned with a burned_at", status)
	}
	s.fails("open_secret", map[string]any{"link": link}, client.CodeNotFound)

	wrong := strings.SplitN(manage, "#1.", 2)[0] + "#1." + strings.Repeat("A", 43)
	s.fails("burn_secret", map[string]any{"manage_link": wrong}, client.CodeNotFound)
}

// TestBurnSecretAlreadyRead covers a secret burned after the last read and
// one burned with views left after a read.
func TestBurnSecretAlreadyRead(t *testing.T) {
	for _, views := range []int{1, 2} {
		t.Run(fmt.Sprintf("views=%d", views), func(t *testing.T) {
			s := connect(t, true)
			shared := s.ok("share_secret", map[string]any{"text": "read then burn", "views": views})
			link, _ := shared["link"].(string)
			manage, _ := shared["manage_link"].(string)
			s.ok("open_secret", map[string]any{"link": link})
			out := s.ok("burn_secret", map[string]any{"manage_link": manage})
			if out["burned"] != true || out["already_read"] != true {
				t.Fatalf("burn result = %v, want burned true and already_read true", out)
			}
		})
	}
}

// TestRequestRespondAnswer runs the request flow end to end through the tools.
func TestRequestRespondAnswer(t *testing.T) {
	s := connect(t, true)

	created := s.ok("create_request", map[string]any{"ttl": "48h"})
	public, _ := created["public_link"].(string)
	private, _ := created["private_link"].(string)
	if !strings.Contains(public, "#2.") || !strings.Contains(private, "/open#2.") {
		t.Fatalf("links = %q, %q", public, private)
	}
	if created["expires_at"] == "" {
		t.Fatal("create_request returned no expiry")
	}

	if out := s.ok("respond_request", map[string]any{"public_link": public, "text": "the answer is 42"}); out["sent"] != true {
		t.Fatalf("sent = %v, want true", out["sent"])
	}

	// A second answer is the uniform not found, like the CLI.
	s.fails("respond_request", map[string]any{"public_link": public, "text": "again"}, client.CodeNotFound)

	if out := s.ok("read_answer", map[string]any{"private_link": private}); out["text"] != "the answer is 42" {
		t.Fatalf("answer = %v", out["text"])
	}
	s.fails("read_answer", map[string]any{"private_link": private}, client.CodeNotFound)
}

// TestShareWithAPassword covers the optional password of share_secret and
// open_secret.
func TestShareWithAPassword(t *testing.T) {
	s := connect(t, true)

	shared := s.ok("share_secret", map[string]any{"text": "protected", "password": "correct horse"})
	link := shared["link"].(string)

	// The tool without the password cannot open it: the view is not spent.
	s.fails("open_secret", map[string]any{"link": link}, client.CodeNoPrompt)

	if out := s.ok("open_secret", map[string]any{"link": link, "password": "correct horse"}); out["text"] != "protected" {
		t.Fatalf("text = %v", out["text"])
	}
}

// TestLinksToAnotherHostAreRefused keeps the session on the server it was
// configured with, whatever a link says.
func TestLinksToAnotherHostAreRefused(t *testing.T) {
	s := connect(t, true)
	other := "https://other.example"

	calls := map[string]struct {
		tool string
		args map[string]any
	}{
		"open":    {"open_secret", map[string]any{"link": other + "/s/AAAAAAAAAAAAAAAAAAAAAA#1." + strings.Repeat("A", 43)}},
		"status":  {"secret_status", map[string]any{"manage_link": other + "/s/AAAAAAAAAAAAAAAAAAAAAA/manage#1." + strings.Repeat("A", 43)}},
		"burn":    {"burn_secret", map[string]any{"manage_link": other + "/s/AAAAAAAAAAAAAAAAAAAAAA/manage#1." + strings.Repeat("A", 43)}},
		"respond": {"respond_request", map[string]any{"public_link": other + "/r/AAAAAAAAAAAAAAAAAAAAAA#2." + strings.Repeat("A", 43) + "." + strings.Repeat("A", 43), "text": "x"}},
		"answer":  {"read_answer", map[string]any{"private_link": other + "/r/AAAAAAAAAAAAAAAAAAAAAA/open#2." + strings.Repeat("A", 43)}},
	}
	for name, call := range calls {
		t.Run(name, func(*testing.T) {
			s.fails(call.tool, call.args, client.CodeWrongHost)
		})
	}
}

// TestErrorsCarryTheContractCodes keeps the MCP errors the same codes the CLI
// JSON contract uses, so a model can match on one table.
func TestErrorsCarryTheContractCodes(t *testing.T) {
	s := connect(t, true)

	t.Run("usage", func(*testing.T) {
		s.fails("share_secret", map[string]any{"text": "x", "expiry": "not a duration"}, client.CodeUsage)
	})
	t.Run("invalid link", func(*testing.T) {
		s.fails("respond_request", map[string]any{"public_link": "not a link", "text": "x"}, client.CodeInvalidLink)
	})
	t.Run("not found", func(*testing.T) {
		manage := s.api.Server() + "/s/AAAAAAAAAAAAAAAAAAAAAA/manage#1." + strings.Repeat("A", 43)
		s.fails("secret_status", map[string]any{"manage_link": manage}, client.CodeNotFound)
	})
	t.Run("missing required argument", func(*testing.T) {
		// The input schema rejects a call without text before the handler
		// runs, so no record is reserved.
		res, err := s.cs.CallTool(context.Background(), &sdkmcp.CallToolParams{
			Name: "share_secret", Arguments: map[string]any{"views": 2},
		})
		if err != nil {
			t.Fatalf("call: %v", err)
		}
		if !res.IsError {
			t.Fatalf("share_secret without text succeeded: %v", res.Content)
		}
	})
}

// TestEmptyTextUsesMCPSurfaceWords keeps the empty-text error useful to a
// model: same code and exit as the CLI, without CLI flags it cannot pass.
func TestEmptyTextUsesMCPSurfaceWords(t *testing.T) {
	s := connect(t, false)

	for name, args := range map[string]map[string]any{
		"share_secret":    {"text": "  \n"},
		"respond_request": {"public_link": "not a link", "text": "  \n"},
	} {
		t.Run(name, func(t *testing.T) {
			out := s.fails(name, args, client.CodeUsage)
			msg, _ := out["message"].(string)
			if strings.Contains(msg, "--text") {
				t.Fatalf("%s message = %q, want MCP words without CLI flags", name, msg)
			}
			if !strings.Contains(msg, "text") {
				t.Fatalf("%s message = %q, want it to name the text argument", name, msg)
			}
		})
	}
}

// TestDurationSyntax checks both tools accept whole days and refuse mixed,
// negative and zero durations through the shared parser.
func TestDurationSyntax(t *testing.T) {
	s := connect(t, false)

	s.ok("share_secret", map[string]any{"text": "days", "expiry": "3d"})
	s.ok("create_request", map[string]any{"ttl": "7d"})

	for _, tool := range []string{"share_secret", "create_request"} {
		for _, value := range []string{"1d12h", "0d", "-1d", "not a duration"} {
			t.Run(tool+"/"+value, func(_ *testing.T) {
				args := map[string]any{"text": "x", "expiry": value}
				if tool == "create_request" {
					args = map[string]any{"ttl": value}
				}
				s.fails(tool, args, client.CodeUsage)
			})
		}
	}
}

// keys returns the names of a tool map, sorted for a deterministic message.
func keys(m map[string]*sdkmcp.Tool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// TestInstructionsAndCreateRequestPerFilesDir keeps the request guidance
// consistent: without --files-dir the private link goes to the human who asked
// for it; with --files-dir the model keeps it and collects the answer through
// save_answer.
func TestInstructionsAndCreateRequestPerFilesDir(t *testing.T) {
	t.Run("without --files-dir", func(t *testing.T) {
		s := connect(t, false)
		instr := s.cs.InitializeResult().Instructions
		for _, want := range []string{
			"private link must be handed to the human",
			"private link for the human who asked for it",
		} {
			if !strings.Contains(instr, want) {
				t.Fatalf("instructions = %q, want it to contain %q", instr, want)
			}
		}
		if strings.Contains(instr, "keep the private link") || strings.Contains(instr, "save_answer") {
			t.Fatalf("instructions mention file tools without --files-dir: %q", instr)
		}
		desc := s.tools()["create_request"].Description
		if !strings.Contains(desc, "private link to the human who asked for it") {
			t.Fatalf("create_request description = %q", desc)
		}
		if strings.Contains(desc, "save_answer") || strings.Contains(desc, "keep the private link") {
			t.Fatalf("create_request description mentions file tools without --files-dir: %q", desc)
		}
	})

	t.Run("with --files-dir", func(t *testing.T) {
		s := connectFiles(t, false, t.TempDir())
		instr := s.cs.InitializeResult().Instructions
		for _, want := range []string{
			"keep the private link",
			"send only the public link",
			"collect the answer with save_answer",
		} {
			if !strings.Contains(instr, want) {
				t.Fatalf("instructions = %q, want it to contain %q", instr, want)
			}
		}
		if strings.Contains(instr, "private link must be handed to the human") {
			t.Fatalf("instructions still hand over the private link with --files-dir: %q", instr)
		}
		desc := s.tools()["create_request"].Description
		lower := strings.ToLower(desc)
		for _, want := range []string{
			"keep the private link",
			"send only the public link",
			"collect the answer with save_answer",
		} {
			if !strings.Contains(lower, want) {
				t.Fatalf("create_request description = %q, want it to contain %q", desc, want)
			}
		}
		if strings.Contains(desc, "private link to the human who asked for it") {
			t.Fatalf("create_request description still hands over the private link with --files-dir: %q", desc)
		}
	})
}

// TestAnswerToolsMentionPolitePolling keeps the not-found-while-unanswered
// guidance in the tool descriptions and messages.
func TestAnswerToolsMentionPolitePolling(t *testing.T) {
	t.Run("read_answer", func(t *testing.T) {
		s := connect(t, true)
		desc := s.tools()["read_answer"].Description
		for _, want := range []string{"nobody has answered yet", "poll politely", "per minute"} {
			if !strings.Contains(desc, want) {
				t.Fatalf("read_answer description = %q, want %q", desc, want)
			}
		}
		created := s.ok("create_request", map[string]any{"ttl": "48h"})
		out := s.fails("read_answer", map[string]any{"private_link": created["private_link"]}, client.CodeNotFound)
		msg, _ := out["message"].(string)
		if !strings.Contains(msg, "nobody has answered yet: try again later") {
			t.Fatalf("read_answer message = %q", msg)
		}
	})

	t.Run("save_answer", func(t *testing.T) {
		dir := t.TempDir()
		s := connectFiles(t, false, dir)
		desc := s.tools()["save_answer"].Description
		for _, want := range []string{"nobody has answered yet", "poll politely", "per minute"} {
			if !strings.Contains(desc, want) {
				t.Fatalf("save_answer description = %q, want %q", desc, want)
			}
		}
		created := s.ok("create_request", map[string]any{"ttl": "48h"})
		out := s.fails("save_answer", map[string]any{
			"private_link": created["private_link"], "name": "unanswered.txt",
		}, client.CodeNotFound)
		msg, _ := out["message"].(string)
		if !strings.Contains(msg, "nobody has answered yet: try again later") {
			t.Fatalf("save_answer message = %q", msg)
		}
		if _, err := os.Stat(filepath.Join(dir, "unanswered.txt")); err == nil {
			t.Fatal("save_answer to an unanswered request left a file behind")
		}
	})
}

// TestExactToolListForTheFourCombinations pins the exact tool set for each
// combination of --files-dir and --allow-read. --files-dir adds only the
// write-only save tools; no sealbox tool reads a local file.
func TestExactToolListForTheFourCombinations(t *testing.T) {
	base := []string{"burn_secret", "create_request", "respond_request", "secret_status", "share_secret"}
	read := []string{"open_secret", "read_answer"}
	save := []string{"save_answer", "save_secret"}
	tests := []struct {
		name      string
		filesDir  string
		allowRead bool
		want      []string
	}{
		{"neither flag", "", false, base},
		{"allow-read only", "", true, append(append([]string{}, base...), read...)},
		{"files-dir only", t.TempDir(), false, append(append([]string{}, base...), save...)},
		{"both flags", t.TempDir(), true, append(append(append([]string{}, base...), read...), save...)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := connectFiles(t, tt.allowRead, tt.filesDir)
			have := s.tools()
			got := keys(have)
			want := slices.Clone(tt.want)
			slices.Sort(want)
			if !slices.Equal(got, want) {
				t.Fatalf("tools = %v, want exactly %v", got, want)
			}
		})
	}
}

// TestShareSecretDescriptionGuidesSiblings keeps the tool description and the
// server instructions clear about what share_secret is for and where a secret
// that is not in the model's context should go instead.
func TestShareSecretDescriptionGuidesSiblings(t *testing.T) {
	for name, s := range map[string]*session{
		"without --files-dir": connect(t, false),
		"with --files-dir":    connectFiles(t, false, t.TempDir()),
	} {
		t.Run(name, func(t *testing.T) {
			desc := s.tools()["share_secret"].Description
			for _, want := range []string{
				"already in your context",
				"create_request",
				"sealbox-cli share --text-file",
			} {
				if !strings.Contains(desc, want) {
					t.Fatalf("share_secret description = %q, want %q", desc, want)
				}
			}
			instr := s.cs.InitializeResult().Instructions
			for _, want := range []string{
				"share_secret",
				"already in your context",
				"create_request",
				"sealbox-cli share --text-file",
			} {
				if !strings.Contains(instr, want) {
					t.Fatalf("instructions = %q, want %q", instr, want)
				}
			}
		})
	}
}

// TestShareViewsAcceptsWholeNumberString accepts a view count quoted as a
// string, while a value that is not a whole number stays a usage error that
// names the argument.
func TestShareViewsAcceptsWholeNumberString(t *testing.T) {
	s := connect(t, false)

	out := s.ok("share_secret", map[string]any{"text": "quoted views", "views": "3"})
	if views, _ := out["views"].(float64); views != 3 {
		t.Fatalf("views = %v, want 3 from the string \"3\"", out["views"])
	}

	for _, bad := range []any{"3.5", "abc", "", true, []any{"3"}} {
		t.Run(fmt.Sprintf("%v", bad), func(t *testing.T) {
			out := s.fails("share_secret", map[string]any{"text": "x", "views": bad}, client.CodeUsage)
			msg, _ := out["message"].(string)
			if !strings.Contains(msg, "views") {
				t.Fatalf("message = %q, want it to name views", msg)
			}
			if strings.Contains(msg, "--") {
				t.Fatalf("message = %q, want no CLI flag", msg)
			}
		})
	}
	for _, high := range []any{101, "101"} {
		t.Run(fmt.Sprintf("at most %v", high), func(t *testing.T) {
			out := s.fails("share_secret", map[string]any{"text": "x", "views": high}, client.CodeUsage)
			if msg, _ := out["message"].(string); msg != "views must be at most 100" {
				t.Fatalf("message = %q, want %q", msg, "views must be at most 100")
			}
		})
	}
}

// TestMCPErrorsAreContractJSONWithoutFlags checks that schema errors are the
// contract error object with code usage, and that no MCP error names a CLI
// flag instead of the tool argument.
func TestMCPErrorsAreContractJSONWithoutFlags(t *testing.T) {
	dir := t.TempDir()
	s := connectFiles(t, true, dir)
	protected := s.ok("share_secret", map[string]any{"text": "guarded", "password": "pw"})
	created := s.ok("create_request", map[string]any{"ttl": "48h"})

	flag := regexp.MustCompile(`--[a-z][a-z0-9-]*`)
	check := func(t *testing.T, out map[string]any) {
		t.Helper()
		msg, _ := out["message"].(string)
		if loc := flag.FindString(msg); loc != "" {
			t.Fatalf("error message = %q, want no CLI flag such as %q", msg, loc)
		}
	}

	schemaErrors := []struct {
		name string
		tool string
		args map[string]any
		// names is the argument the message has to name.
		names string
	}{
		{"wrong type", "share_secret", map[string]any{"text": 424242}, "text"},
		{"unknown argument", "share_secret", map[string]any{"text": "x", "frobnicate": 424242}, "frobnicate"},
		{"missing required argument", "share_secret", map[string]any{"views": 1}, "text"},
	}
	for _, tt := range schemaErrors {
		t.Run("schema/"+tt.name, func(t *testing.T) {
			out := s.fails(tt.tool, tt.args, client.CodeUsage)
			check(t, out)
			msg, _ := out["message"].(string)
			if !strings.Contains(msg, strconv.Quote(tt.names)) {
				t.Fatalf("message = %q, want it to name %q", msg, tt.names)
			}
			if strings.Contains(msg, "424242") {
				t.Fatalf("message = %q, want it without the refused value", msg)
			}
		})
	}

	surfaceErrors := []struct {
		name string
		tool string
		args map[string]any
		code client.Code
	}{
		{"views cap", "share_secret", map[string]any{"text": "x", "views": 101}, client.CodeUsage},
		{"expiry cap", "share_secret", map[string]any{"text": "x", "expiry": "8000h"}, client.CodeUsage},
		{"ttl cap", "create_request", map[string]any{"ttl": "800h"}, client.CodeUsage},
		{"expiry syntax", "share_secret", map[string]any{"text": "x", "expiry": "1d12h"}, client.CodeUsage},
		{"empty secret", "share_secret", map[string]any{"text": "  "}, client.CodeUsage},
		{"empty answer", "respond_request", map[string]any{"public_link": created["public_link"], "text": "  "}, client.CodeUsage},
		{"password needed", "open_secret", map[string]any{"link": protected["link"]}, client.CodeNoPrompt},
		{"saved password needed", "save_secret", map[string]any{"link": protected["link"], "name": "guarded.txt"}, client.CodeNoPrompt},
		{"unanswered", "read_answer", map[string]any{"private_link": created["private_link"]}, client.CodeNotFound},
	}
	for _, tt := range surfaceErrors {
		t.Run("surface/"+tt.name, func(t *testing.T) {
			check(t, s.fails(tt.tool, tt.args, tt.code))
		})
	}
}
