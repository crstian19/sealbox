package cli

import (
	"fmt"
	"time"

	"github.com/spf13/cobra"

	"github.com/crstian19/sealbox/internal/suite2"
)

// requestCmd creates a request-a-secret record (§4.2) and prints both links.
func (a *app) requestCmd() *cobra.Command {
	var ttl time.Duration
	cmd := &cobra.Command{
		Use:   "request",
		Short: "Create a request-a-secret link and print both links",
		Long: `request publishes a post-quantum X-Wing public key and prints two links:

  public   send it to whoever has the secret. They can answer once, and only
           the private link can decrypt the answer.
  private  open it to read the answer. It is stored nowhere else: save it now.

Only the public key reaches the server; the private link carries the request
master M, which never leaves this machine.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return a.request(cmd, ttl)
		},
	}
	cmd.Flags().DurationVar(&ttl, "ttl", 0, "how long the request stays open, e.g. 48h (server default: 7 days)")
	return cmd
}

// request runs the requester side of suite 2.
func (a *app) request(cmd *cobra.Command, ttl time.Duration) error {
	ctx := cmd.Context()
	server, err := a.serverURL("")
	if err != nil {
		return err
	}
	cl := a.apiClient(server)
	res, err := cl.reserveRequest(ctx)
	if err != nil {
		return err
	}
	ttlSeconds, err := requestTTL(ttl, res.Limits)
	if err != nil {
		return err
	}
	id, err := decodeID(res.ID)
	if err != nil {
		return fmt.Errorf("the server sent a bad id: %w", err)
	}
	creatorToken, err := decodeToken(res.CreatorToken)
	if err != nil {
		return fmt.Errorf("the server sent a bad creator token: %w", err)
	}
	m, err := randomKey()
	if err != nil {
		return err
	}
	keys, err := suite2.DeriveKeys(m, id)
	if err != nil {
		return fmt.Errorf("derive the request keys: %w", err)
	}
	readHash := suite2.TokenHash(keys.ReadToken)
	respondHash := suite2.TokenHash(keys.RespondToken)
	err = cl.completeRequest(ctx, res.ID, creatorToken, completeRequestBody{
		PK:          b64u(keys.PublicKey),
		ReadHash:    b64u(readHash[:]),
		RespondHash: b64u(respondHash[:]),
		TTLSeconds:  ttlSeconds,
	})
	if err != nil {
		return err
	}
	public, private, err := requestLinkURLs(server, res.ID, keys.HPK[:], keys.R, m)
	if err != nil {
		return err
	}

	// The public link pipes; the private link is a capability that exists only
	// here, so it goes to stderr with its warning.
	if err := line(cmd.OutOrStdout(), public); err != nil {
		return fmt.Errorf("write the public link: %w", err)
	}
	err = lines(cmd.ErrOrStderr(),
		"",
		"Public link (send it to whoever has the secret):",
		public,
		"",
		"Private link (open it to read the answer):",
		private,
		"",
		"The private link is stored nowhere else: save it now, or the answer is lost.",
	)
	if err != nil {
		return fmt.Errorf("write the links: %w", err)
	}
	return nil
}

// requestTTL turns --ttl into whole seconds and checks it against the server
// limits (§4.3). Zero means the server default.
func requestTTL(d time.Duration, lim requestLimits) (int, error) {
	if d == 0 {
		return 0, nil
	}
	if d < time.Second || d%time.Second != 0 {
		return 0, usageErrorf("--ttl must be at least 1s and a whole number of seconds")
	}
	secs := int(d / time.Second)
	if lim.MaxTTLSeconds > 0 && secs > lim.MaxTTLSeconds {
		return 0, usageErrorf("--ttl must be at most %s", time.Duration(lim.MaxTTLSeconds)*time.Second)
	}
	return secs, nil
}
