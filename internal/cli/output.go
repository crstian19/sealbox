package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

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
	OK    bool             `json:"ok"`
	Error client.JSONError `json:"error"`
	// Result is what a command finished before it failed. Only
	// `open --output-dir` has one: its view is spent, so the caller has to know
	// which files exist.
	Result any `json:"result,omitempty"`
}

// partialError is a failure that still has a result to report.
type partialError struct {
	error
	result any
}

func (e partialError) Unwrap() error { return e.error }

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
	code, _ := classify(err)
	out := jsonFailureEnvelope{Error: client.JSONErrorOf(code, err)}
	var partial partialError
	if errors.As(err, &partial) {
		out.Result = partial.result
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
