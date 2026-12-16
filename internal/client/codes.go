package client

import (
	"errors"
	"fmt"
	"math"
	"time"
)

// This file is the error contract an agent relies on: the exit code of the
// process and the error.code of the JSON envelope (README, "Use with AI
// agents"). Both surfaces, the terminal CLI and the MCP server, report these
// codes and nothing else. Codes are added, never renamed or repurposed, and
// codes_test.go pins the mapping so a refactor cannot change it by accident.

// Process exit codes.
const (
	// ExitOK is the status of a command that succeeded.
	ExitOK = 0
	// ExitFailure is the status of any failure without a more specific code.
	ExitFailure = 1
	// ExitUsage is the status of bad arguments, flags or environment.
	ExitUsage = 2
	// ExitNotFound is the uniform not found (§5): unknown link, wrong key,
	// wrong password, expired, burned, already opened, already answered.
	ExitNotFound = 5
	// ExitRefused is the status of a refusal: a key that does not match the
	// link, plain HTTP to a remote host, a server that only lets signed-in
	// users create.
	ExitRefused = 6
	// ExitRateLimited is the status of a 429: the caller must wait.
	ExitRateLimited = 7
)

// Code is the stable, machine-readable error code of the JSON envelope.
type Code string

// The codes of the contract.
const (
	// CodeError is any failure without a more specific code.
	CodeError Code = "error"
	// CodeUnreachable is a server the client could not reach.
	CodeUnreachable Code = "unreachable"
	// CodeUsage is a bad argument, flag or environment.
	CodeUsage Code = "usage"
	// CodeInvalidLink is a value that is not a link sealbox understands.
	CodeInvalidLink Code = "invalid_link"
	// CodeNoPrompt is a needed password that cannot be asked for.
	CodeNoPrompt Code = "no_prompt"
	// CodeNotFound is the uniform not found.
	CodeNotFound Code = "not_found"
	// CodeRefused is a request the client will not carry out.
	CodeRefused Code = "refused"
	// CodeKeyMismatch is a request link whose H(pk) does not match the key the
	// server returned; nothing is sent.
	CodeKeyMismatch Code = "key_mismatch"
	// CodePlainHTTP is plain HTTP to a host that is not loopback.
	CodePlainHTTP Code = "plain_http"
	// CodeLoginRequired is an instance that only lets signed-in users create.
	CodeLoginRequired Code = "login_required"
	// CodeWrongHost is a link that points at another server.
	CodeWrongHost Code = "wrong_host"
	// CodeRateLimited is a 429; the error carries retry_after.
	CodeRateLimited Code = "rate_limited"
)

// exitFor binds every code to its process status, in one place.
var exitFor = map[Code]int{
	CodeError:         ExitFailure,
	CodeUnreachable:   ExitFailure,
	CodeUsage:         ExitUsage,
	CodeInvalidLink:   ExitUsage,
	CodeNoPrompt:      ExitUsage,
	CodeNotFound:      ExitNotFound,
	CodeRefused:       ExitRefused,
	CodeKeyMismatch:   ExitRefused,
	CodePlainHTTP:     ExitRefused,
	CodeLoginRequired: ExitRefused,
	CodeWrongHost:     ExitRefused,
	CodeRateLimited:   ExitRateLimited,
}

// Error is a failure with a stable code. Every failure the client returns is
// one of these, so the CLI and the MCP server cannot disagree about it.
type Error struct {
	// Code is the machine-readable code of the contract.
	Code Code
	// Err is the human message; it never carries secret content.
	Err error
	// RetryAfter is the wait of a rate-limited failure, zero otherwise.
	RetryAfter time.Duration
}

// Error implements error.
func (e *Error) Error() string { return e.Err.Error() }

// Unwrap exposes the message, so errors.Is still matches a sentinel.
func (e *Error) Unwrap() error { return e.Err }

// Exit is the process status of the code.
func (e *Error) Exit() int { return exitFor[e.Code] }

// newError builds a coded error, so a code and its exit status cannot drift
// apart, from an already formatted message.
func newError(code Code, retryAfter time.Duration, err error) *Error {
	return &Error{Code: code, Err: err, RetryAfter: retryAfter}
}

// Errorf builds a coded error from a format string.
func Errorf(code Code, format string, args ...any) *Error {
	return newError(code, 0, fmt.Errorf(format, args...))
}

// Usagef is Errorf with the usage code: the arguments or the environment are
// wrong and the caller can fix them.
func Usagef(format string, args ...any) *Error {
	return Errorf(CodeUsage, format, args...)
}

// Sentinel failures that start deep inside the client and are wrapped by the
// code that raises them. They are values, so errors.Is keeps working through
// any number of %w.
var (
	// ErrNotFound is the one error every 404 maps to (§5): unknown id, wrong
	// key, wrong password, expired, burned, already opened and already
	// answered must stay indistinguishable.
	ErrNotFound = newError(CodeNotFound, 0,
		errors.New("not found: the link is wrong, it expired, or it was already used"))

	// ErrInvalidLink is the base of every link error: the value is never a
	// link sealbox understands.
	ErrInvalidLink = newError(CodeInvalidLink, 0, errors.New("not a sealbox link"))

	// ErrLoginRequired is returned when the server only lets signed-in users
	// create (§5, auth on). The CLI does not sign in.
	ErrLoginRequired = newError(CodeLoginRequired, 0,
		errors.New("this server only lets signed-in users create secrets: "+
			"share from the web UI instead (the CLI does not sign in)"))

	// ErrKeyMismatch stops a respond when the link's H(pk) does not match the
	// key the server returned (§4.2).
	ErrKeyMismatch = newError(CodeKeyMismatch, 0,
		errors.New("the request link does not match the key the server returned "+
			"(H(pk) mismatch): refusing to send the answer"))

	// ErrPlainHTTP is plain HTTP to a host that is not loopback: the key would
	// travel in clear.
	ErrPlainHTTP = newError(CodePlainHTTP, 0,
		errors.New("refusing plain HTTP to a remote host: use https "+
			"(plain HTTP is allowed only to 127.0.0.1, localhost or ::1)"))

	// ErrNoPrompt is a needed password that cannot be asked for: there is no
	// terminal, or the caller asked for JSON and never promised one.
	ErrNoPrompt = newError(CodeNoPrompt, 0,
		errors.New("a password is needed and it cannot be asked for: "+
			"pass --password-file, or run without --json on a terminal"))

	// ErrWrongHost is a link that names another server than the one this client
	// is bound to. The MCP server refuses it: the model cannot point a tool
	// somewhere else for the session.
	ErrWrongHost = newError(CodeWrongHost, 0,
		errors.New("the link points at another server than the configured one: refusing"))

	// ErrEmptySecret is a share with no secret text. Each surface adds the
	// words of its own interface, while the code stays usage and exit 2.
	ErrEmptySecret = newError(CodeUsage, 0, errors.New("the secret is empty"))

	// ErrHasFiles is an Open of a secret with attachments, which Open cannot
	// save. The terminal client adds the flag that can.
	ErrHasFiles = newError(CodeRefused, 0,
		errors.New("this secret has file attachments: open the link in a web browser"))

	// ErrAnswerHasFiles is an Answer of a response with attachments, which
	// answering to text or one output file cannot save. The check runs before
	// the single view is spent.
	ErrAnswerHasFiles = newError(CodeRefused, 0,
		errors.New("this answer has file attachments: it cannot be saved as text"))

	// ErrInterrupted is a transfer the caller cancelled.
	ErrInterrupted = newError(CodeError, 0, errors.New("interrupted"))

	// ErrEmptyAnswer is a response with no answer text. Each surface adds the
	// words of its own interface, while the code stays usage and exit 2.
	ErrEmptyAnswer = newError(CodeUsage, 0, errors.New("the answer is empty"))
)

// Classify maps any error to its code and process status.
func Classify(err error) (Code, int) {
	if err == nil {
		return "", ExitOK
	}
	var e *Error
	if errors.As(err, &e) {
		return e.Code, e.Exit()
	}
	return CodeError, ExitFailure
}

// RetryAfter reports the wait of a rate-limited error, when it has one.
func RetryAfter(err error) (time.Duration, bool) {
	var e *Error
	if errors.As(err, &e) && e.Code == CodeRateLimited && e.RetryAfter > 0 {
		return e.RetryAfter, true
	}
	return 0, false
}

// JSONError is the failure object of the agent contract: the --json error of
// the CLI and the payload of an MCP tool error carry exactly this shape.
type JSONError struct {
	// Code is the stable code of the contract.
	Code string `json:"code"`
	// Exit is the process status that code maps to.
	Exit int `json:"exit"`
	// Message is the text for a human; it never carries secret content.
	Message string `json:"message"`
	// RetryAfter is the wait of a 429 in whole seconds, absent otherwise.
	RetryAfter *int `json:"retry_after,omitempty"`
}

// JSONErrorOf renders err as the error object of the contract with the code
// the caller resolved: the CLI maps cobra's own argument errors to usage
// before it calls this, the MCP server uses Classify.
func JSONErrorOf(code Code, err error) JSONError {
	out := JSONError{Code: string(code), Exit: exitFor[code], Message: err.Error()}
	if secs, ok := retryAfterSeconds(err); ok {
		out.RetryAfter = &secs
	}
	return out
}

// retryAfterSeconds is the wait of a rate-limited error in whole seconds.
func retryAfterSeconds(err error) (int, bool) {
	wait, ok := RetryAfter(err)
	if !ok {
		return 0, false
	}
	return retrySeconds(wait), true
}

// retrySeconds rounds a wait up to whole seconds, never below one: a caller
// that retries sooner than the server allows earns another 429.
func retrySeconds(wait time.Duration) int {
	secs := int(math.Ceil(wait.Seconds()))
	if secs < 1 {
		secs = 1
	}
	return secs
}
