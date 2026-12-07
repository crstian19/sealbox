// Package cli implements the sealbox terminal client: share, open, request,
// respond and answer.
//
// It uses internal/suite1 and internal/suite2 for every derivation and
// envelope, so the protocol lives in exactly one place (the protocol spec); this
// package only wraps the API calls of §5 and the link formats of §3.2, §3.7
// and §4.2. The CLI is the sealbox client that does not trust the JavaScript
// the server sends (threat model, accepted limitations).
//
// Nothing but the secret is ever written to stdout, so `open` and `answer`
// pipe. Everything else, including errors, goes to stderr.
package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"

	"charm.land/fang/v2"
	"github.com/spf13/cobra"
	"golang.org/x/term"
)

// Exit codes. 2 is the conventional usage error; every runtime failure is 1.
const (
	// ExitOK is returned when the command succeeded.
	ExitOK = 0
	// ExitFailure is returned for every runtime failure.
	ExitFailure = 1
	// ExitUsage is returned when the arguments or the environment are wrong.
	ExitUsage = 2
)

// maxTextInput bounds what the CLI reads from stdin or --text. The server
// enforces its own, lower limit (SEALBOX_MAX_TEXT_BYTES, 64 KiB by default);
// this only stops a runaway pipe before it fills memory.
const maxTextInput = 1 << 20

// Options are the process dependencies. The zero value is the real process:
// os.Stdin, os.Stdout, os.Stderr and os.Getenv. Tests inject buffers, a
// scripted stdin and a password reader, so no command touches a terminal.
type Options struct {
	// Stdin is where the secret text and answers are read from.
	Stdin io.Reader
	// Stdout carries the secret and the links that are meant to be piped.
	Stdout io.Writer
	// Stderr carries prompts, labels, warnings and errors.
	Stderr io.Writer
	// Getenv reads environment variables; nil means os.Getenv.
	Getenv func(string) string
	// Client is the HTTP client; nil means one with a total timeout, a
	// response size cap and no redirects to another host.
	Client *http.Client
	// ReadPassword asks for a password without echoing it. nil asks the
	// terminal (/dev/tty, or stdin when that is a terminal).
	ReadPassword func(prompt string) (string, error)
}

// Execute runs the CLI with args (without the program name) and returns the
// error, if any; use ExitCode for the process status. fang prints the error on
// stderr before returning it.
func Execute(ctx context.Context, version string, args []string, opts Options) error {
	a := newApp(opts)
	root := a.rootCmd()
	root.SetArgs(args)
	handler := plainErrorHandler
	if isTerminal(a.opts.Stderr) {
		handler = fang.DefaultErrorHandler
	}
	return fang.Execute(ctx, root,
		fang.WithVersion(version),
		fang.WithErrorHandler(handler),
		fang.WithNotifySignal(os.Interrupt),
	)
}

// plainErrorHandler prints a failure as one plain line. Piped stderr stays
// greppable: no styling, no padding, no trailing period.
func plainErrorHandler(w io.Writer, _ fang.Styles, err error) {
	_, _ = io.WriteString(w, err.Error()+"\n")
}

// isTerminal reports whether w is a terminal, so errors are styled only where
// a person reads them.
func isTerminal(w io.Writer) bool {
	f, ok := w.(interface{ Fd() uintptr })
	return ok && term.IsTerminal(int(f.Fd()))
}

// ExitCode maps an Execute error to the process exit code.
func ExitCode(err error) int {
	if err == nil {
		return ExitOK
	}
	var usage usageError
	if errors.As(err, &usage) {
		return ExitUsage
	}
	return ExitFailure
}

// usageError marks a failure caused by the arguments or the environment, so
// the process exits 2 instead of 1.
type usageError struct{ err error }

func (e usageError) Error() string { return e.err.Error() }

func (e usageError) Unwrap() error { return e.err }

// usageErrorf builds a usageError without wrapping.
func usageErrorf(format string, args ...any) error {
	return usageError{err: fmt.Errorf(format, args...)}
}

// app carries the injected dependencies and the --server flag.
type app struct {
	opts   Options
	getenv func(string) string
	server string
}

// newApp fills the zero Options with the real process.
func newApp(opts Options) *app {
	if opts.Stdin == nil {
		opts.Stdin = os.Stdin
	}
	if opts.Stdout == nil {
		opts.Stdout = os.Stdout
	}
	if opts.Stderr == nil {
		opts.Stderr = os.Stderr
	}
	if opts.Getenv == nil {
		opts.Getenv = os.Getenv
	}
	return &app{opts: opts, getenv: opts.Getenv}
}

// rootCmd builds the command tree. Every Execute call builds a fresh tree, so
// flag values never leak between invocations (tests run many commands).
func (a *app) rootCmd() *cobra.Command {
	root := &cobra.Command{
		Use:   "sealbox-cli",
		Short: "Share one-time secrets from the terminal",
		Long: `sealbox-cli talks to a sealbox server (the protocol spec) without trusting the
JavaScript it serves: every key is derived here, in Go.

  share     seal a text secret and print its one-time link
  open      open a secret link once and print the text
  request   create a request-a-secret link so someone can send you a secret
  respond   answer a request with a secret, from its public link
  answer    open the answer of your request, from its private link

The secret text and the links meant for piping go to stdout; labels, prompts,
warnings and errors go to stderr.`,
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.SetOut(a.opts.Stdout)
	root.SetErr(a.opts.Stderr)
	root.PersistentFlags().StringVar(&a.server, "server", "",
		"server URL (default $"+envServer+", or the link's own origin)")
	root.SetFlagErrorFunc(func(_ *cobra.Command, err error) error {
		return usageError{err: sanitizeFlagError(err)}
	})
	root.AddCommand(a.shareCmd(), a.openCmd(), a.requestCmd(), a.respondCmd(), a.answerCmd())
	return root
}

// sanitizeFlagError keeps a mistyped --password value out of the error: the
// flag takes no value, because a password on the command line is visible in the
// process list and in shell history.
func sanitizeFlagError(err error) error {
	if strings.Contains(err.Error(), `for "--password" flag`) {
		return errors.New("--password takes no value: the password is asked on the terminal, without echo")
	}
	return err
}

// linkArg requires exactly one positional argument, the link.
func linkArg(command string) cobra.PositionalArgs {
	return func(_ *cobra.Command, args []string) error {
		switch len(args) {
		case 1:
			return nil
		case 0:
			return usageErrorf("%s needs a link argument", command)
		default:
			return usageErrorf("%s takes one link argument, not %d", command, len(args))
		}
	}
}

// line writes s and a newline to w. The CLI never uses fmt.Print* (forbidigo):
// printed data can carry ids and tokens.
func line(w io.Writer, s string) error {
	_, err := io.WriteString(w, s+"\n")
	return err
}

// lines writes every string on its own line, stopping at the first error.
func lines(w io.Writer, ss ...string) error {
	for _, s := range ss {
		if err := line(w, s); err != nil {
			return err
		}
	}
	return nil
}

// writeText writes the secret exactly as it was sealed: no extra newline, so
// `sealbox-cli open "$link" > secret.txt` reproduces the bytes.
func writeText(w io.Writer, text string) error {
	_, err := io.WriteString(w, text)
	return err
}

// readText returns the text of a command: the --text value when the flag was
// given, else everything on stdin, verbatim (a trailing newline is part of the
// secret, so nothing is trimmed).
func (a *app) readText(cmd *cobra.Command, flagValue string) (string, error) {
	if cmd.Flags().Changed("text") {
		return flagValue, nil
	}
	b, err := io.ReadAll(io.LimitReader(a.opts.Stdin, maxTextInput+1))
	if err != nil {
		return "", fmt.Errorf("read the text from stdin: %w", err)
	}
	if len(b) > maxTextInput {
		return "", usageErrorf("the text is larger than %d bytes", maxTextInput)
	}
	return string(b), nil
}

// password asks for a password without echo.
func (a *app) password(prompt string) (string, error) {
	if a.opts.ReadPassword != nil {
		pw, err := a.opts.ReadPassword(prompt)
		if err != nil {
			return "", err
		}
		if pw == "" {
			return "", errors.New("the password cannot be empty")
		}
		return pw, nil
	}
	return readPassword(prompt, a.opts.Stderr)
}

// readPassword asks for a password on the terminal. It reads /dev/tty when it
// can, so `cat secret | sealbox-cli share --password` still prompts, and falls
// back to stdin when stdin is a terminal (Windows has no /dev/tty).
func readPassword(prompt string, stderr io.Writer) (string, error) {
	f, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		if !term.IsTerminal(int(os.Stdin.Fd())) {
			return "", errors.New("a password is needed but there is no terminal to ask for it")
		}
		return promptPassword(prompt, int(os.Stdin.Fd()), stderr)
	}
	defer func() { _ = f.Close() }()
	return promptPassword(prompt, int(f.Fd()), stderr)
}

// promptPassword writes the prompt on stderr and reads a line from the
// terminal named by fd without echo.
func promptPassword(prompt string, fd int, stderr io.Writer) (string, error) {
	if !term.IsTerminal(fd) {
		return "", errors.New("a password is needed but there is no terminal to ask for it")
	}
	if _, err := io.WriteString(stderr, prompt); err != nil {
		return "", fmt.Errorf("write the prompt: %w", err)
	}
	pw, err := term.ReadPassword(fd)
	_, _ = io.WriteString(stderr, "\n")
	if err != nil {
		return "", fmt.Errorf("read the password: %w", err)
	}
	if len(pw) == 0 {
		return "", errors.New("the password cannot be empty")
	}
	return string(pw), nil
}
