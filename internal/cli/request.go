package cli

import (
	"github.com/spf13/cobra"

	"github.com/crstian19/sealbox/internal/client"
)

// requestJSON is the result object of `request --json`.
type requestJSON struct {
	PublicLink  string `json:"public_link"`
	PrivateLink string `json:"private_link"`
	ExpiresAt   string `json:"expires_at"`
}

// requestCmd creates a request-a-secret record (§4.2) and prints both links.
func (a *app) requestCmd() *cobra.Command {
	var ttl string
	cmd := &cobra.Command{
		Use:   "request",
		Short: "Create a request-a-secret link and print both links",
		Long: `request publishes a post-quantum X-Wing public key and prints two links:

  public   send it to whoever has the secret. They can answer once, and only
           the private link can decrypt the answer.
  private  open it to read the answer. It is stored nowhere else: save it now.

Only the public key reaches the server; the private link carries the request
master M, which never leaves this machine. Without --json the public link goes
to stdout and both links go to stderr with their labels.

--ttl accepts a Go duration such as 48h, or whole days such as 3d or 7d.`,
		Example: `  sealbox-cli request --server https://sealbox.example --ttl 48h
  sealbox-cli request --json --ttl 48h >> requests.json`,
		Args: usageArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, _ []string) error {
			return a.request(cmd, ttl)
		},
	}
	cmd.Flags().StringVar(&ttl, "ttl", "", "how long the request stays open, e.g. 48h or 7d (server default: 7 days)")
	return cmd
}

// request runs the requester side of suite 2.
func (a *app) request(cmd *cobra.Command, ttlValue string) error {
	ttl, err := durationFlag("--ttl", ttlValue)
	if err != nil {
		return err
	}
	svc, err := a.service("")
	if err != nil {
		return err
	}
	res, err := svc.Request(cmd.Context(), client.RequestOptions{TTL: ttl, TTLName: "--ttl"})
	if err != nil {
		return err
	}
	return a.result(cmd, requestJSON{
		PublicLink:  res.PublicLink,
		PrivateLink: res.PrivateLink,
		ExpiresAt:   client.TimeText(res.ExpiresAt),
	}, func() error { return a.printRequest(cmd, res) })
}

// printRequest is the text form of request: the public link pipes, the private
// link is a capability that exists only here, so it goes to stderr with its
// warning.
func (a *app) printRequest(cmd *cobra.Command, res client.RequestResult) error {
	if err := line(cmd.OutOrStdout(), res.PublicLink); err != nil {
		return err
	}
	err := lines(cmd.ErrOrStderr(),
		"",
		"Public link (send it to whoever has the secret):",
		res.PublicLink,
		"",
		"Private link (open it to read the answer):",
		res.PrivateLink,
		"",
		"The private link is stored nowhere else: save it now, or the answer is lost.",
	)
	if err != nil {
		return err
	}
	return nil
}
