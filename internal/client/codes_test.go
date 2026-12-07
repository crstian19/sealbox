package client

import (
	"errors"
	"fmt"
	"testing"
	"time"
)

// TestExitCodesAreStable pins the process statuses. They are the interface an
// agent scripts against: 0 is success, 1 a generic failure, 2 a mistake it can
// fix, 5 the uniform not found, 6 a refusal, 7 a wait. Renumbering one breaks
// every caller, so this test fails instead.
func TestExitCodesAreStable(t *testing.T) {
	want := map[string]int{
		"ExitOK":          ExitOK,
		"ExitFailure":     ExitFailure,
		"ExitUsage":       ExitUsage,
		"ExitNotFound":    ExitNotFound,
		"ExitRefused":     ExitRefused,
		"ExitRateLimited": ExitRateLimited,
	}
	pinned := map[string]int{
		"ExitOK":          0,
		"ExitFailure":     1,
		"ExitUsage":       2,
		"ExitNotFound":    5,
		"ExitRefused":     6,
		"ExitRateLimited": 7,
	}
	for name, exit := range want {
		if exit != pinned[name] {
			t.Fatalf("%s = %d, want %d", name, exit, pinned[name])
		}
	}
}

// TestCodesAreStable pins every error.code, its spelling and its exit status.
// Codes are added, never renamed or repurposed: a caller matches on the string,
// and the README table documents it.
func TestCodesAreStable(t *testing.T) {
	want := map[Code]struct {
		spelling string
		exit     int
	}{
		CodeError:         {"error", ExitFailure},
		CodeUnreachable:   {"unreachable", ExitFailure},
		CodeUsage:         {"usage", ExitUsage},
		CodeInvalidLink:   {"invalid_link", ExitUsage},
		CodeNoPrompt:      {"no_prompt", ExitUsage},
		CodeNotFound:      {"not_found", ExitNotFound},
		CodeRefused:       {"refused", ExitRefused},
		CodeKeyMismatch:   {"key_mismatch", ExitRefused},
		CodePlainHTTP:     {"plain_http", ExitRefused},
		CodeLoginRequired: {"login_required", ExitRefused},
		CodeWrongHost:     {"wrong_host", ExitRefused},
		CodeRateLimited:   {"rate_limited", ExitRateLimited},
	}
	if len(want) != len(exitFor) {
		t.Fatalf("exitFor has %d codes, the pinned table %d: add the new code here and to the README",
			len(exitFor), len(want))
	}
	for code, w := range want {
		if string(code) != w.spelling {
			t.Fatalf("code %q is spelled %q, want %q", code, string(code), w.spelling)
		}
		if got := exitFor[code]; got != w.exit {
			t.Fatalf("%s exits %d, want %d", code, got, w.exit)
		}
		// The error type must report the same status, so a caller can read it
		// off the value it already has.
		if got := (&Error{Code: code, Err: errors.New("x")}).Exit(); got != w.exit {
			t.Fatalf("%s Error.Exit = %d, want %d", code, got, w.exit)
		}
	}
}

// TestClassify pins the error → (code, exit) mapping the JSON envelope and the
// MCP server both report.
func TestClassify(t *testing.T) {
	sentinels := []struct {
		err  error
		code Code
		exit int
	}{
		{nil, "", ExitOK},
		{ErrNotFound, CodeNotFound, ExitNotFound},
		{ErrInvalidLink, CodeInvalidLink, ExitUsage},
		{ErrLoginRequired, CodeLoginRequired, ExitRefused},
		{ErrKeyMismatch, CodeKeyMismatch, ExitRefused},
		{ErrPlainHTTP, CodePlainHTTP, ExitRefused},
		{ErrNoPrompt, CodeNoPrompt, ExitUsage},
		{ErrWrongHost, CodeWrongHost, ExitRefused},
		{Usagef("bad flag"), CodeUsage, ExitUsage},
		{Refusedf(CodeRefused, "not here"), CodeRefused, ExitRefused},
		{Errorf(CodeUnreachable, "no route"), CodeUnreachable, ExitFailure},
		{fmt.Errorf("wrapped: %w", ErrNotFound), CodeNotFound, ExitNotFound},
		{fmt.Errorf("wrapped: %w", Usagef("x")), CodeUsage, ExitUsage},
		{errors.New("something else"), CodeError, ExitFailure},
		{rateLimitedError(3 * time.Second), CodeRateLimited, ExitRateLimited},
	}
	for _, tt := range sentinels {
		code, exit := Classify(tt.err)
		if code != tt.code || exit != tt.exit {
			t.Fatalf("Classify(%v) = %s/%d, want %s/%d", tt.err, code, exit, tt.code, tt.exit)
		}
	}

	// A 429 carries the wait the caller must respect.
	err := rateLimitedError(3 * time.Second)
	wait, ok := RetryAfter(err)
	if !ok || wait != 3*time.Second {
		t.Fatalf("RetryAfter = %v, %v, want 3s", wait, ok)
	}
	if _, ok := RetryAfter(ErrNotFound); ok {
		t.Fatal("a not found error reported a retry delay")
	}

	// A rate limit of zero still asks for at least one second on the wire.
	if err := rateLimitedError(0); err == nil {
		t.Fatal("rateLimitedError(0) is nil")
	} else if _, ok := RetryAfter(err); ok {
		t.Fatal("a zero retry delay must not be reported as a wait")
	}
}
