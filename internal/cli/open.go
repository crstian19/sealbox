package cli

import (
	"errors"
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

// openDirJSON is the result object of `open --output-dir --json`: names, paths
// and sizes, never content.
type openDirJSON struct {
	Note      *savedJSON   `json:"note,omitempty"`
	Files     []savedJSON  `json:"files"`
	Failed    []failedJSON `json:"failed,omitempty"`
	ViewsLeft int          `json:"views_left"`
}

// savedJSON is one saved file. Name is the sender's; Path is where it went,
// which can end in another name.
type savedJSON struct {
	Name  string `json:"name"`
	Path  string `json:"path"`
	Bytes int64  `json:"bytes"`
}

// failedJSON is one file that could not be saved.
type failedJSON struct {
	Name  string `json:"name"`
	Error string `json:"error"`
}

// openFlags are the flags of `open`.
type openFlags struct {
	passwordFile string
	output       string
	outputDir    string
}

// openCmd opens a secret link once and prints the text or saves the files
// (§3.2, §3.6, §6.1).
func (a *app) openCmd() *cobra.Command {
	var o openFlags
	cmd := &cobra.Command{
		Use:   "open <link>",
		Short: "Open a secret link once and print its text, or save its files",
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

A secret with file attachments needs --output-dir DIR. Without it the command
is refused before the view is spent. DIR must exist and must not be writable by
group or others. Every attachment is saved there, and the text of the secret, if
any, as note.txt. All are new files with mode 0600.

Names come from the sender, so they are cleaned: only the last part of a path is
kept, control and invisible characters go, and a leading dot or dash gets a "_"
in front. A name that is taken gets a number, as in "report (1).pdf"; nothing is
overwritten. Room for the declared sizes is written before the view is spent, so
a full disk costs no view.

A file gets its final name only after its last byte is verified. A dropped
download continues without spending another view. If a file still fails, the
others are kept, the command exits 1 and says which files were saved and which
were not; with --json that list is in result, next to error.`,
		Example: `  sealbox-cli open "https://sealbox.example/s/<id>#1.<key>"
  sealbox-cli open --json "https://sealbox.example/s/<id>#1.<key>"
  sealbox-cli open --json --password-file ~/.sealbox-pw "$link"
  sealbox-cli open --output secret.txt --json "$link"
  sealbox-cli open --output-dir ~/received "$link"`,
		Args: usageArgs(linkArg("open")),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.open(cmd, args[0], o)
		},
	}
	cmd.Flags().StringVar(&o.passwordFile, "password-file", "",
		"read the password from FILE (mode 0600) instead of asking")
	cmd.Flags().StringVar(&o.output, "output", "",
		"write the secret to FILE (mode 0600, never overwritten) instead of stdout")
	cmd.Flags().StringVar(&o.outputDir, "output-dir", "",
		"save the attachments, and the text as note.txt, as new files in DIR")
	return cmd
}

// open runs the read side of the link flow.
func (a *app) open(cmd *cobra.Command, raw string, o openFlags) error {
	output := o.output
	toDir := cmd.Flags().Changed("output-dir")
	if toDir && cmd.Flags().Changed("output") {
		return client.Usagef("--output and --output-dir are exclusive: pass one of them")
	}
	// The link's own origin is the fallback server, so parse it first: an
	// invalid link fails here, before any request.
	origin, err := client.LinkOrigin(raw)
	if err != nil {
		return err
	}
	pw, err := a.passwordSource(o.passwordFile)
	if err != nil {
		return err
	}
	svc, err := a.service(origin)
	if err != nil {
		return err
	}
	if toDir {
		return a.openToDir(cmd, svc, client.OpenOptions{Link: raw, Password: pw}, o.outputDir)
	}
	if output == "" {
		res, err := svc.Open(cmd.Context(), client.OpenOptions{
			Link:     raw,
			Password: pw,
		})
		if err != nil {
			return withOutputDir(err)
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
		return withOutputDir(err)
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

// withOutputDir names the flag that saves attachments when err is their
// refusal.
func withOutputDir(err error) error {
	if errors.Is(err, client.ErrHasFiles) {
		return client.Errorf(client.CodeRefused,
			"this secret has file attachments: pass --output-dir DIR to save them, or open the link in a web browser")
	}
	return err
}

// openToDir saves the attachments and the text of a secret in dir.
func (a *app) openToDir(cmd *cobra.Command, svc *client.Client, o client.OpenOptions, dir string) error {
	root, err := localfile.Open(dir)
	if err != nil {
		return client.Usagef("%v", err)
	}
	defer func() { _ = root.Close() }()
	res, openErr := svc.OpenToDir(cmd.Context(), o, root)
	return a.dirResult(cmd, res, openErr, "The secret was empty: nothing was saved")
}

// dirResult reports one directory save, complete or partial, with the same
// result fields for a secret and for a request answer. A partial failure keeps
// the result, because the single view is already spent.
func (a *app) dirResult(cmd *cobra.Command, res client.OpenDirResult, runErr error, emptyMsg string) error {
	if runErr != nil && len(res.Failed) == 0 {
		return runErr // nothing was read
	}
	out := openDirJSON{Files: make([]savedJSON, 0, len(res.Files)), ViewsLeft: res.ViewsLeft}
	if res.Note != nil {
		note := savedJSON(*res.Note)
		out.Note = &note
	}
	for _, f := range res.Files {
		out.Files = append(out.Files, savedJSON(f))
	}
	for _, f := range res.Failed {
		out.Failed = append(out.Failed, failedJSON{Name: f.Name, Error: f.Err.Error()})
	}
	if runErr != nil {
		return partialError{error: runErr, result: out}
	}
	return a.result(cmd, out, func() error {
		saved := out.Files
		if out.Note != nil {
			saved = append([]savedJSON{*out.Note}, saved...)
		}
		for _, f := range saved {
			if err := line(cmd.ErrOrStderr(), fmt.Sprintf("Saved %d bytes to %s", f.Bytes, f.Path)); err != nil {
				return err
			}
		}
		if len(saved) == 0 {
			return line(cmd.ErrOrStderr(), emptyMsg)
		}
		return nil
	})
}
