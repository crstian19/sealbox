package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unicode"
	"unicode/utf8"

	"github.com/spf13/cobra"

	"github.com/crstian19/sealbox/internal/client"
)

// shareFlags are the flags of `share`.
type shareFlags struct {
	views        int
	expiry       string
	password     bool
	passwordFile string
	text         string
	textFile     string
	files        []string
	manage       bool
	maxFailed    int
}

// shareJSON is the result object of `share --json`.
type shareJSON struct {
	Link       string `json:"link"`
	ManageLink string `json:"manage_link,omitempty"`
	ExpiresAt  string `json:"expires_at"`
	Views      int    `json:"views"`
	// Files and Note say what went into a share with --file.
	Files []sharedFileJSON `json:"files,omitempty"`
	Note  *bool            `json:"note,omitempty"`
}

// sharedFileJSON is one attachment of `share --json`: the name the recipient
// sees and its size.
type sharedFileJSON struct {
	Name  string `json:"name"`
	Bytes int64  `json:"bytes"`
}

// shareCmd seals one secret (§3.1), text or files, and prints its one-time link.
func (a *app) shareCmd() *cobra.Command {
	var o shareFlags
	cmd := &cobra.Command{
		Use:   "share",
		Short: "Seal a text secret or files and print the one-time link",
		Long: `share reserves a record, encrypts the secret with a fresh key and uploads only
ciphertext. The link that opens it is printed on stdout and nothing else, so
it pipes. The key lives in the fragment after # and never reaches the server.

The secret comes from --text, --text-file or stdin, verbatim (a trailing
newline is part of the secret). A password (--password) is asked on the
terminal without echo, or read from --password-file; it is never a flag value,
because arguments are visible in the process list and in shell history.

--file PATH attaches a file; repeat it for more. The recipient sees the base
name and the size, never the path, so two files with the same base name are
refused: rename one. Only regular files are sent. The count and the sizes are
checked against the server limits before anything is created. If a file cannot
be sent, or changes size while it is read, the share fails as a whole and no
link is printed.

With --file the text is an optional note next to the files, and stdin is read
only when you ask for it with --text-file -. Without that, a pipe on stdin is
ignored, so a script or an agent whose stdin stays open does not hang.

With --json the password is never asked: pass --password-file, or a secret that
needs one fails with no_prompt (exit 2) instead of hanging.

--expiry accepts a Go duration such as 24h, or whole days such as 3d or 7d.`,
		Example: `  sealbox-cli share --server https://sealbox.example --expiry 24h < secret.txt
  sealbox-cli share --json --text "hunter2" --views 2 --manage
  sealbox-cli share --json --text-file secret.txt --password-file ~/.sealbox-pw
  sealbox-cli share --file report.pdf --file keys.zip --text "the Q3 files"
  make-note | sealbox-cli share --file report.pdf --text-file -`,
		Args: usageArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, _ []string) error {
			return a.share(cmd, o)
		},
	}
	f := cmd.Flags()
	f.IntVar(&o.views, "views", 0, "how many times the link can be opened (server default: 1)")
	f.StringVar(&o.expiry, "expiry", "", "how long the link stays valid, e.g. 24h or 3d (server default)")
	f.BoolVar(&o.password, "password", false, "protect the secret with a password, asked on the terminal")
	f.StringVar(&o.passwordFile, "password-file", "", "read the password from FILE (mode 0600) instead of asking")
	f.StringVar(&o.text, "text", "", "the secret text (default: read stdin, verbatim; with --file: no note)")
	f.StringVar(&o.textFile, "text-file", "", "read the secret text from FILE, verbatim (- is stdin)")
	f.StringArrayVar(&o.files, "file", nil, "attach the file at PATH (repeatable)")
	f.BoolVar(&o.manage, "manage", false, "also print the manage link (status and burn)")
	f.IntVar(&o.maxFailed, "max-failed", 0, "burn the secret after this many wrong password/key attempts (0 = off; server sets the cap). Anyone who learns the link id (e.g. from server or proxy logs) can trigger the burn, so use it only where that denial is acceptable")
	return cmd
}

// share runs the link flow.
func (a *app) share(cmd *cobra.Command, o shareFlags) error {
	expiry, err := durationFlag("--expiry", o.expiry)
	if err != nil {
		return err
	}
	files, err := openShareFiles(o.files)
	defer func() {
		for _, f := range files {
			_ = f.File.Close()
		}
	}()
	if err != nil {
		return err
	}
	text, err := a.readOptionalText(cmd, files, o.text, o.textFile)
	if err != nil {
		return err
	}
	pw, err := a.passwordSource(o.passwordFile)
	if err != nil {
		return err
	}
	svc, err := a.service("")
	if err != nil {
		return err
	}
	// --password-file implies protection: a caller that hands over a password
	// file wants the secret protected by it.
	res, err := svc.Share(cmd.Context(), client.ShareOptions{
		Text:       text,
		Files:      files,
		Views:      o.views,
		ViewsName:  "--views",
		Expiry:     expiry,
		ExpiryName: "--expiry",
		Protect:    o.password || o.passwordFile != "",
		Password:   pw,
		Manage:     o.manage,
		MaxFailed:  o.maxFailed,
	})
	if err != nil {
		if errors.Is(err, client.ErrEmptySecret) {
			return client.Usagef("the secret is empty: pass --text, --text-file or pipe the text on stdin")
		}
		return err
	}
	out := shareJSON{
		Link:       res.Link,
		ManageLink: res.ManageLink,
		ExpiresAt:  client.TimeText(res.ExpiresAt),
		Views:      res.Views,
	}
	if len(files) > 0 {
		note := text != ""
		out.Note = &note
		for _, f := range files {
			out.Files = append(out.Files, sharedFileJSON{Name: f.Name, Bytes: f.Size})
		}
	}
	return a.result(cmd, out, func() error {
		if err := a.printShare(cmd, res); err != nil || len(files) == 0 {
			return err
		}
		note := "without a note"
		if text != "" {
			note = "with a note"
		}
		return line(cmd.ErrOrStderr(), fmt.Sprintf("Files sealed: %d, %s", len(files), note))
	})
}

// readOptionalText reads the secret or note of a command that takes --file.
// With files the text is optional, and stdin is not read unless --text-file -
// asks for it: an open pipe with nothing in it looks the same as a slow note.
func (a *app) readOptionalText(cmd *cobra.Command, files []client.ShareFile, text, textFile string) (string, error) {
	if len(files) == 0 || cmd.Flags().Changed("text") || textFile != "" {
		return a.readText(cmd, text, textFile)
	}
	return "", nil
}

// openShareFiles opens every --file once. The size is the one of the open file,
// so a path that is replaced later changes nothing. It returns what it opened
// even on an error, for the caller to close.
func openShareFiles(paths []string) ([]client.ShareFile, error) {
	files := make([]client.ShareFile, 0, len(paths))
	seen := make(map[string]bool, len(paths))
	for _, path := range paths {
		// Without O_NONBLOCK the open of a named pipe waits for a writer.
		f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0) //nolint:gosec // the caller names the file it wants sealed
		if err != nil {
			var pe *fs.PathError
			if errors.As(err, &pe) {
				err = pe.Err // the path is quoted below
			}
			return files, client.Usagef("cannot read --file %q: %v", path, err)
		}
		name := filepath.Base(path)
		files = append(files, client.ShareFile{Name: name, File: f})
		st, err := f.Stat()
		if err != nil {
			return files, client.Usagef("cannot read --file %q: %v", name, err)
		}
		if !st.Mode().IsRegular() {
			return files, client.Usagef("--file %q is not a regular file", path)
		}
		if !utf8.ValidString(name) || strings.ContainsFunc(name, unicode.IsControl) {
			return files, client.Usagef("--file %q has control characters or invalid text in its name: rename it", path)
		}
		if seen[name] {
			return files, client.Usagef("two files are named %q: the recipient sees only that name, so rename one", name)
		}
		seen[name] = true
		files[len(files)-1].Size = st.Size()
	}
	return files, nil
}

// printShare is the text form of share: the link alone on stdout, so
// `link=$(sealbox-cli share ...)` works, and the manage link (a second
// capability) on stderr with its warning.
func (a *app) printShare(cmd *cobra.Command, res client.ShareResult) error {
	if err := line(cmd.OutOrStdout(), res.Link); err != nil {
		return err
	}
	if res.ManageLink == "" {
		return nil
	}
	err := lines(cmd.ErrOrStderr(),
		"",
		"Manage link (shows the status and can burn the secret; it is stored nowhere else):",
		res.ManageLink,
	)
	if err != nil {
		return err
	}
	return nil
}
