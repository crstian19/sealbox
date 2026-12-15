package cli

import (
	"errors"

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
	manage       bool
}

// shareJSON is the result object of `share --json`.
type shareJSON struct {
	Link       string `json:"link"`
	ManageLink string `json:"manage_link,omitempty"`
	ExpiresAt  string `json:"expires_at"`
	Views      int    `json:"views"`
}

// shareCmd seals one text secret (§3.1) and prints its one-time link.
func (a *app) shareCmd() *cobra.Command {
	var o shareFlags
	cmd := &cobra.Command{
		Use:   "share",
		Short: "Seal a text secret and print its one-time link",
		Long: `share reserves a record, encrypts the text with a fresh key and uploads only
ciphertext. The link that opens it is printed on stdout and nothing else, so
it pipes. The key lives in the fragment after # and never reaches the server.

The secret comes from --text, --text-file or stdin, verbatim (a trailing
newline is part of the secret). A password (--password) is asked on the
terminal without echo, or read from --password-file; it is never a flag value,
because arguments are visible in the process list and in shell history.

With --json the password is never asked: pass --password-file, or a secret that
needs one fails with no_prompt (exit 2) instead of hanging.

--expiry accepts a Go duration such as 24h, or whole days such as 3d or 7d.`,
		Example: `  sealbox-cli share --server https://sealbox.example --expiry 24h < secret.txt
  sealbox-cli share --json --text "hunter2" --views 2 --manage
  sealbox-cli share --json --text-file secret.txt --password-file ~/.sealbox-pw`,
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
	f.StringVar(&o.text, "text", "", "the secret text (default: read stdin, verbatim)")
	f.StringVar(&o.textFile, "text-file", "", "read the secret text from FILE, verbatim")
	f.BoolVar(&o.manage, "manage", false, "also print the manage link (status and burn)")
	return cmd
}

// share runs the link flow for a text secret.
func (a *app) share(cmd *cobra.Command, o shareFlags) error {
	expiry, err := durationFlag("--expiry", o.expiry)
	if err != nil {
		return err
	}
	text, err := a.readText(cmd, o.text, o.textFile)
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
		Text:     text,
		Views:    o.views,
		Expiry:   expiry,
		Protect:  o.password || o.passwordFile != "",
		Password: pw,
		Manage:   o.manage,
	})
	if err != nil {
		if errors.Is(err, client.ErrEmptySecret) {
			return client.Usagef("the secret is empty: pass --text, --text-file or pipe the text on stdin")
		}
		return err
	}
	return a.result(cmd, shareJSON{
		Link:       res.Link,
		ManageLink: res.ManageLink,
		ExpiresAt:  client.TimeText(res.ExpiresAt),
		Views:      res.Views,
	}, func() error { return a.printShare(cmd, res) })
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
