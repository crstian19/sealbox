// Package cli implements the sealbox terminal client: share, open, request,
// respond, answer, status, burn and mcp.
//
// The command layer is thin on purpose: every flow lives in internal/client,
// which the MCP server uses too, so the two agent surfaces cannot disagree
// about a derivation. What belongs here is the agent contract of the README
// ("Use with AI agents"): the --json envelope, the exit codes, where a
// password may come from, and help texts written for a model reading them.
//
// Nothing but the answer is ever written to stdout without --json, so `open`
// and `answer` pipe. Everything else, including errors, goes to stderr.
package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"runtime"
	"strings"
	"time"

	"charm.land/fang/v2"
	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/crstian19/sealbox/internal/client"
)

// maxTextInput bounds what the CLI reads from stdin or --text-file. The server
// enforces its own, lower limit (SEALBOX_MAX_TEXT_BYTES, 64 KiB by default);
// this only stops a runaway pipe before it fills memory.
const maxTextInput = 1 << 20

// Options are the process dependencies. The zero value is the real process:
// os.Stdin, os.Stdout, os.Stderr and os.Getenv. Tests inject buffers, a
// scripted stdin and a password reader, so no command touches a terminal.
type Options struct {
	// Stdin is where the secret text and answers are read from.
	Stdin io.Reader
	// Stdout carries the JSON envelope, the secret and the links that are
	// meant to be piped.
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
// error, if any; use ExitCode for the process status. The error handler prints
// it before returning: one JSON object on stdout with --json, one line on
// stderr otherwise.
func Execute(ctx context.Context, version string, args []string, opts Options) error {
	// Decided before parsing, so even a bad flag is reported as JSON to a
	// caller that asked for JSON.
	jsonMode := wantsJSON(args)
	a := newApp(opts)
	a.version = version
	root := a.rootCmd()
	root.SetArgs(args)
	return fang.Execute(ctx, root,
		fang.WithVersion(version),
		fang.WithErrorHandler(a.errorHandler(jsonMode)),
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
		return client.ExitOK
	}
	_, exit := classify(err)
	return exit
}

// app carries the injected dependencies and the flags of one invocation.
type app struct {
	opts   Options
	getenv func(string) string
	// json is the --json flag of this invocation.
	json bool
	// server is the --server flag of this invocation.
	server string
	// version is what the binary reports (--version, MCP implementation).
	version string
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
		Short: "Share one-time secrets from the terminal, built to be driven by an agent",
		Long: `sealbox-cli talks to a sealbox server (the protocol spec) without trusting the
JavaScript it serves: every key is derived here, in Go.

  share     seal a text secret or files and print the one-time link
  open      open a secret link once and print the text, or save its files
  request   create a request-a-secret link so someone can send you a secret
  respond   answer a request with a secret, from its public link
  answer    open the answer of your request, from its private link
  status    read the state, views and timestamps of a secret from its manage link
  burn      burn a secret with its manage link so it can no longer be opened
  mcp       run a Model Context Protocol server on stdio, for a model to use

Every command takes --json and then prints exactly one object on stdout:
{"ok": true, "result": {...}} or {"ok": false, "error": {"code", "exit",
"message"}}. Exit codes: 0 ok, 1 error, 2 usage, 5 not found, 6 refused,
7 rate limited. Passwords never come from a flag value or the environment:
use --password-file (mode 0600) or a prompt on the terminal, and with --json
always pass --password-file (otherwise the command fails with no_prompt).

--expiry and --ttl accept a Go duration such as 24h or 48h, or whole days
such as 3d or 7d.

Without --json the secret text and the links meant for piping go to stdout;
labels, prompts, warnings and errors go to stderr.`,
		SilenceUsage:  true,
		SilenceErrors: true,
		Args:          usageArgs(cobra.NoArgs),
		RunE:          missingSubcommand,
	}
	root.SetOut(a.opts.Stdout)
	root.SetErr(a.opts.Stderr)
	root.PersistentFlags().BoolVar(&a.json, "json", false,
		"print one JSON object on stdout: {\"ok\": true, \"result\": {...}} or {\"ok\": false, \"error\": {...}}")
	root.PersistentFlags().StringVar(&a.server, "server", "",
		"server URL (default $"+client.EnvServer+", or the link's own origin)")
	root.SetFlagErrorFunc(func(_ *cobra.Command, err error) error {
		return client.Usagef("%v", sanitizeFlagError(err))
	})
	root.AddCommand(a.shareCmd(), a.openCmd(), a.requestCmd(), a.respondCmd(), a.answerCmd(),
		a.statusCmd(), a.burnCmd(), a.mcpCmd())
	return root
}

// missingSubcommand makes the CLI without a subcommand (or with an unknown
// one) a usage error with the stable JSON shape, instead of printing help and
// exiting 0. It prints no help text: stdout has to be one JSON document when
// the caller asked for JSON, and the error already says where to look.
func missingSubcommand(cmd *cobra.Command, args []string) error {
	if len(args) > 0 {
		return client.Usagef("unknown subcommand %q for %q: run `%s --help`",
			args[0], cmd.CommandPath(), cmd.CommandPath())
	}
	return client.Usagef("missing subcommand for %q: run `%s --help`",
		cmd.CommandPath(), cmd.CommandPath())
}

// sanitizeFlagError keeps a mistyped --password value out of the error: the
// flag takes no value, because a password on the command line is visible in the
// process list and in shell history.
func sanitizeFlagError(err error) error {
	if strings.Contains(err.Error(), `for "--password" flag`) {
		return errors.New("--password takes no value: the password comes from --password-file or a terminal prompt")
	}
	return err
}

// usageArgs wraps a cobra argument validator so its errors carry the usage
// code of the contract.
func usageArgs(v cobra.PositionalArgs) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		if err := v(cmd, args); err != nil {
			return client.Usagef("%v", err)
		}
		return nil
	}
}

// linkArg requires exactly one positional argument, the link.
func linkArg(command string) cobra.PositionalArgs {
	return func(_ *cobra.Command, args []string) error {
		switch len(args) {
		case 1:
			return nil
		case 0:
			return client.Usagef("%s needs a link argument", command)
		default:
			return client.Usagef("%s takes one link argument, not %d", command, len(args))
		}
	}
}

// durationFlag parses the duration of a flag through the shared parser, naming
// the flag in the usage error. Empty means the server default.
func durationFlag(flag, value string) (time.Duration, error) {
	if value == "" {
		return 0, nil
	}
	d, err := client.ParseDuration(value)
	if err != nil {
		return 0, client.Usagef("%s %q is not a duration: use whole days such as 3d or a Go duration such as 24h", flag, value)
	}
	return d, nil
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
// given, the --text-file content when that one was, else everything on stdin,
// verbatim (a trailing newline is part of the secret, so nothing is trimmed).
// --text-file - is stdin too.
func (a *app) readText(cmd *cobra.Command, value, file string) (string, error) {
	switch {
	case cmd.Flags().Changed("text") && file != "":
		return "", client.Usagef("--text and --text-file are exclusive: pass one of them")
	case cmd.Flags().Changed("text"):
		return value, nil
	case file != "" && file != "-":
		return readTextFile(file)
	}
	b, err := readAll(cmd.Context(), io.LimitReader(a.opts.Stdin, maxTextInput+1))
	if err != nil {
		return "", fmt.Errorf("read the text from stdin: %w", err)
	}
	if len(b) > maxTextInput {
		return "", client.Usagef("the text is larger than %d bytes", maxTextInput)
	}
	return string(b), nil
}

// readAll is io.ReadAll that gives up when ctx ends: a read of a terminal or of
// a pipe nobody closes does not notice a Ctrl+C. The abandoned read ends with
// the process.
func readAll(ctx context.Context, r io.Reader) ([]byte, error) {
	type result struct {
		data []byte
		err  error
	}
	done := make(chan result, 1)
	go func() {
		data, err := io.ReadAll(r)
		done <- result{data, err}
	}()
	select {
	case res := <-done:
		return res.data, res.err
	case <-ctx.Done():
		return nil, client.ErrInterrupted
	}
}

// readTextFile reads a file named by --text-file, verbatim, with the same cap
// as stdin.
func readTextFile(path string) (string, error) {
	f, err := os.Open(path) //nolint:gosec // the caller names the file it wants sealed
	if err != nil {
		return "", client.Usagef("cannot read --text-file %q: %v", path, err)
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(io.LimitReader(f, maxTextInput+1))
	if err != nil {
		return "", fmt.Errorf("read --text-file %q: %w", path, err)
	}
	if len(b) > maxTextInput {
		return "", client.Usagef("--text-file %q is larger than %d bytes", path, maxTextInput)
	}
	return string(b), nil
}

// passwordSource says where a password may come from. It is never argv or the
// environment: an agent sets its own environment, and arguments end up in the
// process list and in shell history.
//
// A --password-file is read here, before the command talks to the server, so an
// unreadable or world-readable file fails without creating anything. With
// --json the source never prompts: an agent cannot answer a terminal prompt, so
// a needed password without a file is no_prompt (exit 2), not a command that
// hangs.
func (a *app) passwordSource(file string) (client.PasswordFunc, error) {
	switch {
	case file != "":
		pw, err := readPasswordFile(file)
		if err != nil {
			return nil, err
		}
		return func() (string, error) { return pw, nil }, nil
	case a.json:
		return func() (string, error) { return "", client.ErrNoPrompt }, nil
	default:
		return func() (string, error) { return a.password("Password: ") }, nil
	}
}

// readPasswordFile reads a password file. It refuses one that group or others
// can read (the same rule ssh applies to private keys), because a password
// other users can read is a mistake, not a secret.
func readPasswordFile(path string) (string, error) {
	st, err := os.Stat(path)
	if err != nil {
		return "", client.Usagef("cannot read the password file %q: %v", path, err)
	}
	if !st.Mode().IsRegular() {
		return "", client.Usagef("the password file %q is not a regular file", path)
	}
	if runtime.GOOS != "windows" {
		if perm := st.Mode().Perm(); perm&0o077 != 0 {
			return "", client.Usagef("the password file %q is readable by group or others (mode %04o): chmod 600 it",
				path, perm)
		}
	}
	data, err := os.ReadFile(path) //nolint:gosec // the caller names their own password file
	if err != nil {
		return "", client.Usagef("cannot read the password file %q: %v", path, err)
	}
	return string(bytes.TrimRight(data, "\r\n")), nil
}

// password asks for a password without echo.
func (a *app) password(prompt string) (string, error) {
	if a.opts.ReadPassword != nil {
		pw, err := a.opts.ReadPassword(prompt)
		if err != nil {
			return "", err
		}
		if pw == "" {
			return "", client.Usagef("the password cannot be empty")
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
			return "", client.ErrNoPrompt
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
		return "", client.ErrNoPrompt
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
		return "", client.Usagef("the password cannot be empty")
	}
	return string(pw), nil
}

// service resolves the server URL and builds the client to talk to it.
func (a *app) service(linkOrigin string) (*client.Client, error) {
	raw := strings.TrimSpace(a.server)
	if raw == "" {
		raw = strings.TrimSpace(a.getenv(client.EnvServer))
	}
	if raw == "" {
		raw = linkOrigin
	}
	if raw == "" {
		return nil, client.Usagef("a server URL is required: pass --server or set %s", client.EnvServer)
	}
	return client.New(raw, a.opts.Client)
}
