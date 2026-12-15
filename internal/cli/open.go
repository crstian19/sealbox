package cli

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/crstian19/sealbox/internal/client"
	"github.com/crstian19/sealbox/internal/localfile"
)

// openJSON is the result object of `open --json`.
type openJSON struct {
	Text      string `json:"text"`
	ViewsLeft int    `json:"views_left"`
}

// openFileJSON is the result object of `open --output --json`: the path and
// byte count, never the secret text.
type openFileJSON struct {
	Path      string `json:"path"`
	Bytes     int    `json:"bytes"`
	ViewsLeft int    `json:"views_left"`
}

// openCmd opens a secret link once and prints the text (§3.2, §6.1).
func (a *app) openCmd() *cobra.Command {
	var passwordFile, output string
	cmd := &cobra.Command{
		Use:   "open <link>",
		Short: "Open a secret link once and print its text",
		Long: `open reads the public metadata, asks for the password when the secret has
one, spends one view and prints the text on stdout. Nothing else is written to
stdout, so it pipes:

  sealbox-cli open "$link" > secret.txt

A password is asked on the terminal without echo, or read from
--password-file (mode 0600). A wrong password does not burn the secret: it only
produces the same not_found as a wrong key. With --json no password is ever
asked: a protected secret without --password-file fails with no_prompt.

With --output FILE the secret is written to a new file (mode 0600) instead of
stdout. The target is created before the view is spent and is never overwritten;
the --json result then carries path, bytes and views_left, never text. The file
is removed if the secret cannot be read or written.

A secret with file attachments is refused: the CLI has no file sink, and the
refusal comes before the view is spent.`,
		Example: `  sealbox-cli open "https://sealbox.example/s/<id>#1.<key>"
  sealbox-cli open --json "https://sealbox.example/s/<id>#1.<key>"
  sealbox-cli open --json --password-file ~/.sealbox-pw "$link"
  sealbox-cli open --output secret.txt --json "$link"`,
		Args: usageArgs(linkArg("open")),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.open(cmd, args[0], passwordFile, output)
		},
	}
	cmd.Flags().StringVar(&passwordFile, "password-file", "",
		"read the password from FILE (mode 0600) instead of asking")
	cmd.Flags().StringVar(&output, "output", "",
		"write the secret to FILE (mode 0600, never overwritten) instead of stdout")
	return cmd
}

// open runs the read side of the link flow for a text secret.
func (a *app) open(cmd *cobra.Command, raw, passwordFile, output string) error {
	// The link's own origin is the fallback server, so parse it first: an
	// invalid link fails here, before any request.
	origin, err := client.LinkOrigin(raw)
	if err != nil {
		return err
	}
	pw, err := a.passwordSource(passwordFile)
	if err != nil {
		return err
	}
	svc, err := a.service(origin)
	if err != nil {
		return err
	}
	if output == "" {
		res, err := svc.Open(cmd.Context(), client.OpenOptions{
			Link:     raw,
			Password: pw,
		})
		if err != nil {
			return err
		}
		return a.result(cmd, openJSON{Text: res.Text, ViewsLeft: res.ViewsLeft}, func() error {
			return writeText(cmd.OutOrStdout(), res.Text)
		})
	}
	draft, err := localfile.CreatePath(output)
	if err != nil {
		return client.Usagef("%v", err)
	}
	if err := draft.Reserve(); err != nil {
		return client.Errorf(client.CodeError, "cannot prepare the output file %q: %v", draft.Path(), err)
	}
	res, err := svc.Open(cmd.Context(), client.OpenOptions{
		Link:     raw,
		Password: pw,
	})
	if err != nil {
		_ = draft.Abort()
		return err
	}
	n, err := draft.Commit(res.Text)
	if err != nil {
		return client.Errorf(client.CodeError,
			"the secret was read and spent, but saving it to %q failed: %v", draft.Path(), err)
	}
	out := openFileJSON{Path: draft.Path(), Bytes: n, ViewsLeft: res.ViewsLeft}
	return a.result(cmd, out, func() error {
		return line(cmd.ErrOrStderr(), fmt.Sprintf("Saved %d bytes to %s", n, draft.Path()))
	})
}
