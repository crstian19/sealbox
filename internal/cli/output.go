package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"time"

	"charm.land/fang/v2"
	"github.com/spf13/cobra"

	"github.com/crstian19/sealbox/internal/client"
)

// The JSON contract. Every command with --json prints exactly one of these
// objects on stdout and nothing else; the codes and exit statuses come from
// internal/client/codes.go, so the CLI and the MCP server cannot drift apart.
// It is an API: fields are added, never renamed, and text is not HTML-escaped
// (a link is data, and an agent has to read it back).

// jsonEnvelope is the success object: {"ok": true, "result": {...}}.
type jsonEnvelope struct {
	OK     bool `json:"ok"`
	Result any  `json:"result"`
}

// jsonFailureEnvelope is the failure object: {"ok": false, "error": {...}}.
type jsonFailureEnvelope struct {
	OK    bool      `json:"ok"`
	Error jsonError `json:"error"`
}

// jsonError is the error object: a stable code, the process status it maps to,
// a message for a human, and retry_after when the server asked the caller to
// wait.
type jsonError struct {
	Code       string `json:"code"`
	Exit       int    `json:"exit"`
	Message    string `json:"message"`
	RetryAfter *int   `json:"retry_after,omitempty"`
}

// wantsJSON looks for --json before cobra parses anything, so even a parse
// error is reported as JSON to a caller that asked for it. pflag accepts
// --json=1 and --json=True, so the value is parsed the same way instead of
// only matching =true.
func wantsJSON(args []string) bool {
	for _, a := range args {
		if a == "--" {
			break
		}
		v, ok := strings.CutPrefix(a, "--json")
		if !ok {
			continue
		}
		if v == "" {
			return true
		}
		if b, err := strconv.ParseBool(strings.TrimPrefix(v, "=")); err == nil {
			return b
		}
	}
	return false
}

// classify maps any error to the code and exit status of the contract.
// cobra's own parse errors are usage mistakes the caller can fix.
func classify(err error) (client.Code, int) {
	code, exit := client.Classify(err)
	if code == client.CodeError && isCobraUsage(err) {
		return client.CodeUsage, client.ExitUsage
	}
	return code, exit
}

// cobraUsagePrefixes are the messages cobra builds itself, before a command
// sees the arguments. They are usage errors like any other.
var cobraUsagePrefixes = []string{
	"unknown command", "unknown flag", "unknown shorthand flag", "flag needs an argument",
	"invalid argument", "required flag", "accepts ", "requires at least", "bad flag syntax",
	"command not found",
}

// isCobraUsage reports whether err is one of cobra's own argument errors.
func isCobraUsage(err error) bool {
	for _, p := range cobraUsagePrefixes {
		if strings.HasPrefix(err.Error(), p) {
			return true
		}
	}
	return false
}

// errorHandler reports a failure in the shape the caller asked for: one JSON
// object on stdout with --json, one plain (or styled) line on stderr without.
func (a *app) errorHandler(jsonMode bool) fang.ErrorHandler {
	return func(w io.Writer, styles fang.Styles, err error) {
		if jsonMode {
			_ = writeJSON(a.opts.Stdout, failureFor(err))
			return
		}
		if isTerminal(a.opts.Stderr) {
			fang.DefaultErrorHandler(w, styles, err)
			return
		}
		plainErrorHandler(w, styles, err)
	}
}

// failureFor builds the failure object of the contract.
func failureFor(err error) jsonFailureEnvelope {
	code, exit := classify(err)
	out := jsonFailureEnvelope{Error: jsonError{
		Code:    string(code),
		Exit:    exit,
		Message: err.Error(),
	}}
	if wait, ok := client.RetryAfter(err); ok {
		secs := int(math.Ceil(wait.Seconds()))
		if secs < 1 {
			secs = 1
		}
		out.Error.RetryAfter = &secs
	}
	return out
}

// result prints the success of a command: the JSON envelope with --json, the
// text form (human) without.
func (a *app) result(cmd *cobra.Command, v any, human func() error) error {
	if !a.json {
		return human()
	}
	return writeJSON(cmd.OutOrStdout(), jsonEnvelope{OK: true, Result: v})
}

// writeJSON writes one object, indented and without HTML escaping: paths,
// links and secret text are data, and escaping "&" or "<" would make every
// caller read them back wrong.
func writeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return fmt.Errorf("write the JSON output: %w", err)
	}
	return nil
}

// timeText renders a timestamp of the contract: RFC 3339 in UTC, or "" for the
// zero time (never read, never burned).
func timeText(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}
