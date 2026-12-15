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
}

// respondCmd answers a public request link (§4.2, §4.3).
func (a *app) respondCmd() *cobra.Command {
	var text, textFile string
	cmd := &cobra.Command{
		Use:   "respond <public link>",
		Short: "Answer a request with a secret, from its public link",
		Long: `respond fetches the requester's X-Wing public key, checks it against the H(pk)
carried by the public link, encrypts the answer with HPKE (X-Wing) and uploads
it. If H(pk) does not match, nothing is sent.

The answer comes from --text, --text-file or stdin, verbatim. Only the first
response is accepted: later attempts are not found, and answering needs the
public link (H(pk) and R), not the private one.`,
		Example: `  sealbox-cli respond "$public_link" < answer.txt
  sealbox-cli respond --json --text "the password is hunter2" "$public_link"`,
		Args: usageArgs(linkArg("respond")),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.respond(cmd, args[0], text, textFile)
		},
	}
	cmd.Flags().StringVar(&text, "text", "", "the answer (default: read stdin, verbatim)")
	cmd.Flags().StringVar(&textFile, "text-file", "", "read the answer from FILE, verbatim (- is stdin)")
	return cmd
}

// respond runs the sender side of suite 2.
func (a *app) respond(cmd *cobra.Command, raw, textFlag, textFile string) error {
	origin, err := client.LinkOrigin(raw)
	if err != nil {
		return err
	}
	answer, err := a.readText(cmd, textFlag, textFile)
	if err != nil {
		return err
	}
	svc, err := a.service(origin)
	if err != nil {
		return err
	}
	if err := svc.Respond(cmd.Context(), raw, answer); err != nil {
		if errors.Is(err, client.ErrEmptyAnswer) {
			return client.Usagef("the answer is empty: pass --text, --text-file or pipe it on stdin")
		}
		return err
	}
	return a.result(cmd, respondJSON{Sent: true}, func() error {
		return line(cmd.ErrOrStderr(), "Response sent. The requester can read it once.")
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
	var output string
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
if the answer cannot be read or written.`,
		Example: `  sealbox-cli answer "https://sealbox.example/r/<id>/open#2.<M>"
  sealbox-cli answer --json "https://sealbox.example/r/<id>/open#2.<M>"
  sealbox-cli answer --output answer.txt --json "$private_link"`,
		Args: usageArgs(linkArg("answer")),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.answer(cmd, args[0], output)
		},
	}
	cmd.Flags().StringVar(&output, "output", "",
		"write the answer to FILE (mode 0600, never overwritten) instead of stdout")
	return cmd
}

// answer runs the reader side of suite 2.
func (a *app) answer(cmd *cobra.Command, raw, output string) error {
	origin, err := client.LinkOrigin(raw)
	if err != nil {
		return err
	}
	svc, err := a.service(origin)
	if err != nil {
		return err
	}
	if output == "" {
		text, err := svc.Answer(cmd.Context(), raw)
		if err != nil {
			return err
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
		return err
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
