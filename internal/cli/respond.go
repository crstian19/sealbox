package cli

import (
	"errors"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/crstian19/sealbox/internal/client"
	"github.com/crstian19/sealbox/internal/localfile"
)

// respondJSON is the result object of `respond --json`.
type respondJSON struct {
	Sent bool `json:"sent"`
	// Files and Note say what went into a response with --file.
	Files []sharedFileJSON `json:"files,omitempty"`
	Note  *bool            `json:"note,omitempty"`
}

// respondCmd answers a public request link (§4.2, §4.3).
func (a *app) respondCmd() *cobra.Command {
	var text, textFile string
	var files []string
	cmd := &cobra.Command{
		Use:   "respond <public link>",
		Short: "Answer a request with a secret or files, from its public link",
		Long: `respond fetches the requester's X-Wing public key, checks it against the H(pk)
carried by the public link, encrypts the answer with HPKE (X-Wing) and uploads
it. If H(pk) does not match, nothing is sent.

The answer comes from --text, --text-file or stdin, verbatim. Only the first
response is accepted: later attempts are not found, and answering needs the
public link (H(pk) and R), not the private one.

--file PATH attaches a file; repeat it for more. The requester sees the base
name and the size, never the path, so two files with the same base name are
refused: rename one. Only regular files are sent. The count and the sizes are
checked against the server limits before anything is declared. If a file cannot
be sent, or changes size while it is read, nothing is answered.

With --file the text is an optional note next to the files, and stdin is read
only when you ask for it with --text-file -. Without that, a pipe on stdin is
ignored, so a script or an agent whose stdin stays open does not hang.

A file response is declared first: from that moment nobody else can answer
until the reservation lapses. If an upload or the completion fails, the request
opens again after the reservation lapses; nothing lets the client cancel it.`,
		Example: `  sealbox-cli respond "$public_link" < answer.txt
  sealbox-cli respond --json --text "the password is hunter2" "$public_link"
  sealbox-cli respond --file report.pdf --file keys.zip --text "the Q3 files" "$public_link"
  make-note | sealbox-cli respond --file report.pdf --text-file - "$public_link"`,
		Args: usageArgs(linkArg("respond")),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.respond(cmd, args[0], text, textFile, files)
		},
	}
	cmd.Flags().StringVar(&text, "text", "", "the answer (default: read stdin, verbatim; with --file: no note)")
	cmd.Flags().StringVar(&textFile, "text-file", "", "read the answer from FILE, verbatim (- is stdin)")
	cmd.Flags().StringArrayVar(&files, "file", nil, "attach the file at PATH (repeatable)")
	return cmd
}

// respond runs the sender side of suite 2.
func (a *app) respond(cmd *cobra.Command, raw, textFlag, textFile string, filePaths []string) error {
	origin, err := client.LinkOrigin(raw)
	if err != nil {
		return err
	}
	files, err := openShareFiles(filePaths)
	defer func() {
		for _, f := range files {
			_ = f.File.Close()
		}
	}()
	if err != nil {
		return err
	}
	answer, err := a.readOptionalText(cmd, files, textFlag, textFile)
	if err != nil {
		return err
	}
	svc, err := a.service(origin)
	if err != nil {
		return err
	}
	if err := svc.Respond(cmd.Context(), raw, answer, files...); err != nil {
		if errors.Is(err, client.ErrEmptyAnswer) {
			return client.Usagef("the answer is empty: pass --text, --text-file, --file or pipe it on stdin")
		}
		return err
	}
	out := respondJSON{Sent: true}
	if len(files) > 0 {
		note := answer != ""
		out.Note = &note
		for _, f := range files {
			out.Files = append(out.Files, sharedFileJSON{Name: f.Name, Bytes: f.Size})
		}
	}
	return a.result(cmd, out, func() error {
		if err := line(cmd.ErrOrStderr(), "Response sent. The requester can read it once."); err != nil {
			return err
		}
		if len(files) == 0 {
			return nil
		}
		note := "without a note"
		if answer != "" {
			note = "with a note"
		}
		return line(cmd.ErrOrStderr(), fmt.Sprintf("Files sealed: %d, %s", len(files), note))
	})
}

// answerJSON is the result object of `answer --json`.
type answerJSON struct {
	Text string `json:"text"`
}

// answerFileJSON is the result object of `answer --output --json`: the path
// and byte count, never the answer text.
type answerFileJSON struct {
	Path  string `json:"path"`
	Bytes int    `json:"bytes"`
}

// answerCmd reads the answer of a private request link (§4.2).
func (a *app) answerCmd() *cobra.Command {
	var output, outputDir string
	cmd := &cobra.Command{
		Use:   "answer <private link>",
		Short: "Open the answer of your request, from its private link",
		Long: `answer reads the response of your request, decrypts it and prints the text on
stdout. Reading burns the response: it has a single view, and the private link
is the only key that opens it. If nobody has answered yet it fails with not
found, the same as a wrong link: try again later, politely, because reads are
rate limited per minute.

With --output FILE the answer is written to a new file (mode 0600) instead of
stdout. The target is created before the view is spent and is never overwritten;
the --json result then carries path and bytes, never text. The file is removed
if the answer cannot be read or written.

An answer with file attachments needs --output-dir DIR. Without it the command
is refused before the view is spent. DIR must exist and must not be writable by
group or others. Every attachment is saved there, and the answer text, if any,
as note.txt. All are new files with mode 0600.

Names come from the sender, so they are cleaned: only the last part of a path is
kept, control and invisible characters go, and a leading dot or dash gets a "_"
in front. A name that is taken gets a number, as in "report (1).pdf"; nothing is
overwritten. The response metadata is read first and never burns, and room for
the declared sizes is written before the view is spent, so a full disk costs no
view. A dropped download continues with the same grant. If a file still fails,
the others are kept, the command exits 1 and says which files were saved and
which were not; with --json that list is in result, next to error.`,
		Example: `  sealbox-cli answer "https://sealbox.example/r/<id>/open#2.<M>"
  sealbox-cli answer --json "https://sealbox.example/r/<id>/open#2.<M>"
  sealbox-cli answer --output answer.txt --json "$private_link"
  sealbox-cli answer --output-dir ~/received "$private_link"`,
		Args: usageArgs(linkArg("answer")),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.answer(cmd, args[0], output, outputDir)
		},
	}
	cmd.Flags().StringVar(&output, "output", "",
		"write the answer to FILE (mode 0600, never overwritten) instead of stdout")
	cmd.Flags().StringVar(&outputDir, "output-dir", "",
		"save the attachments, and the text as note.txt, as new files in DIR")
	return cmd
}

// answer runs the reader side of suite 2.
func (a *app) answer(cmd *cobra.Command, raw, output, outputDir string) error {
	toDir := cmd.Flags().Changed("output-dir")
	if toDir && cmd.Flags().Changed("output") {
		return client.Usagef("--output and --output-dir are exclusive: pass one of them")
	}
	origin, err := client.LinkOrigin(raw)
	if err != nil {
		return err
	}
	svc, err := a.service(origin)
	if err != nil {
		return err
	}
	if toDir {
		return a.answerToDir(cmd, svc, raw, outputDir)
	}
	if output == "" {
		text, err := svc.Answer(cmd.Context(), raw)
		if err != nil {
			return withAnswerOutputDir(err)
		}
		return a.result(cmd, answerJSON{Text: text}, func() error {
			return writeText(cmd.OutOrStdout(), text)
		})
	}
	draft, err := localfile.CreatePath(output)
	if err != nil {
		return client.Usagef("%v", err)
	}
	if err := draft.Reserve(); err != nil {
		return client.Errorf(client.CodeError, "cannot prepare the output file %q: %v", draft.Path(), err)
	}
	text, err := svc.Answer(cmd.Context(), raw)
	if err != nil {
		_ = draft.Abort()
		return withAnswerOutputDir(err)
	}
	n, err := draft.Commit(text)
	if err != nil {
		return client.Errorf(client.CodeError,
			"the answer was read and spent, but saving it to %q failed: %v", draft.Path(), err)
	}
	out := answerFileJSON{Path: draft.Path(), Bytes: n}
	return a.result(cmd, out, func() error {
		return line(cmd.ErrOrStderr(), fmt.Sprintf("Saved %d bytes to %s", n, draft.Path()))
	})
}

// withAnswerOutputDir names the flag that saves attachments when err is their
// refusal.
func withAnswerOutputDir(err error) error {
	if errors.Is(err, client.ErrAnswerHasFiles) {
		return client.Errorf(client.CodeRefused,
			"this answer has file attachments: pass --output-dir DIR to save them, or open the link in a web browser")
	}
	return err
}

// answerToDir saves the attachments and the text of an answer in dir.
func (a *app) answerToDir(cmd *cobra.Command, svc *client.Client, raw, dir string) error {
	root, err := localfile.Open(dir)
	if err != nil {
		return client.Usagef("%v", err)
	}
	defer func() { _ = root.Close() }()
	res, runErr := svc.AnswerToDir(cmd.Context(), raw, root)
	return a.dirResult(cmd, res, runErr, "The answer was empty: nothing was saved")
}
