package cli

import (
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/crstian19/sealbox/internal/suite1"
)

// shareOptions are the flags of `share`.
type shareOptions struct {
	views    int
	expiry   time.Duration
	password bool
	text     string
	manage   bool
}

// shareCmd seals one text secret (§3.1) and prints its one-time link.
func (a *app) shareCmd() *cobra.Command {
	var o shareOptions
	cmd := &cobra.Command{
		Use:   "share",
		Short: "Seal a text secret and print its one-time link",
		Long: `share reserves a record, encrypts the text with a fresh key and uploads only
ciphertext. The link that opens it is printed on stdout and nothing else, so
it pipes:

  sealbox-cli share --server https://sealbox.example --expiry 24h < secret.txt

The key lives in the fragment after # and never reaches the server. A password
(--password) is asked on the terminal without echo: never pass it as a flag,
because arguments are visible in the process list and in shell history.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return a.share(cmd, o)
		},
	}
	f := cmd.Flags()
	f.IntVar(&o.views, "views", 0, "how many times the link can be opened (server default: 1)")
	f.DurationVar(&o.expiry, "expiry", 0, "how long the link stays valid, e.g. 24h (server default)")
	f.BoolVar(&o.password, "password", false, "protect the secret with a password, asked on the terminal")
	f.StringVar(&o.text, "text", "", "the secret text (default: read stdin, verbatim)")
	f.BoolVar(&o.manage, "manage", false, "also print the manage link (status and burn) on stderr")
	return cmd
}

// share runs the link flow for a text secret.
func (a *app) share(cmd *cobra.Command, o shareOptions) error {
	ctx := cmd.Context()
	text, err := a.readText(cmd, o.text)
	if err != nil {
		return err
	}
	if strings.TrimSpace(text) == "" {
		return usageErrorf("the secret is empty: pass --text or pipe the text on stdin")
	}

	server, err := a.serverURL("")
	if err != nil {
		return err
	}
	cl := a.apiClient(server)
	lim, err := cl.serverLimits(ctx)
	if err != nil {
		return err
	}
	if err := validateViews(o.views, lim); err != nil {
		return err
	}
	expirySeconds, err := expirySeconds(o.expiry, lim)
	if err != nil {
		return err
	}
	if lim.MaxTextBytes > 0 && len(text) > lim.MaxTextBytes {
		return usageErrorf("the text is %d bytes and this server accepts at most %d", len(text), lim.MaxTextBytes)
	}

	// A password is mixed into the root key (§3.3), so a wrong password is
	// simply a wrong read token and the server cannot test it offline. It is
	// asked before the reservation so an aborted prompt leaves no pending
	// record behind.
	desc := suite1.KDFDesc{}
	var pw []byte
	if o.password {
		pass, passErr := a.password("Password: ")
		if passErr != nil {
			return passErr
		}
		pw = []byte(pass)
		salt, saltErr := randomBytes(suite1.SaltSize)
		if saltErr != nil {
			return saltErr
		}
		desc = suite1.DefaultKDF(salt)
	}

	res, err := cl.reserveSecret(ctx, o.views, expirySeconds)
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
	k, err := randomKey()
	if err != nil {
		return err
	}
	keys, err := suite1.DeriveKeys(k, id, pw, desc)
	if err != nil {
		return fmt.Errorf("derive the keys: %w", err)
	}
	payload, err := suite1.MarshalPayload(suite1.Payload{Kind: suite1.KindText, Text: text})
	if err != nil {
		return fmt.Errorf("encode the payload: %w", err)
	}
	envelope, err := suite1.Seal(keys.EncKey, id, desc, payload)
	if err != nil {
		return fmt.Errorf("encrypt the secret: %w", err)
	}

	lookupHash := suite1.TokenHash(keys.LookupToken)
	readHash := suite1.TokenHash(keys.ReadToken)
	body := completeSecretBody{
		LookupHash: b64u(lookupHash[:]),
		ReadHash:   b64u(readHash[:]),
		Envelope:   b64u(envelope),
	}
	if desc.Set() {
		body.KDF = &kdfBody{
			MKiB: desc.MemoryKiB,
			T:    desc.Time,
			P:    desc.Threads,
			Salt: b64u(desc.Salt),
		}
	}
	if err := cl.completeSecret(ctx, res.ID, creatorToken, body); err != nil {
		return err
	}

	// The link is the only thing on stdout, so `link=$(sealbox-cli share ...)`
	// works; the manage link is a second capability and goes to stderr.
	if err := line(cmd.OutOrStdout(), secretLinkURL(server, res.ID, k)); err != nil {
		return fmt.Errorf("write the link: %w", err)
	}
	if o.manage {
		err = lines(cmd.ErrOrStderr(),
			"",
			"Manage link (shows the status and can burn the secret; it is stored nowhere else):",
			manageLinkURL(server, res.ID, res.ManageToken),
		)
		if err != nil {
			return fmt.Errorf("write the manage link: %w", err)
		}
	}
	return nil
}

// validateViews checks --views against the server limits (§9). Zero means the
// server default; a limit of zero means the server did not report one.
func validateViews(views int, lim limits) error {
	if views == 0 {
		return nil
	}
	if views < 1 {
		return usageErrorf("--views must be at least 1")
	}
	if lim.MaxViews > 0 && views > lim.MaxViews {
		return usageErrorf("--views must be at most %d", lim.MaxViews)
	}
	return nil
}

// expirySeconds turns --expiry into whole seconds and checks it against the
// server limits (§9). Zero means the server default.
func expirySeconds(d time.Duration, lim limits) (int, error) {
	if d == 0 {
		return 0, nil
	}
	if d < time.Second || d%time.Second != 0 {
		return 0, usageErrorf("--expiry must be at least 1s and a whole number of seconds")
	}
	secs := int(d / time.Second)
	if lim.MaxExpirySeconds > 0 && secs > lim.MaxExpirySeconds {
		return 0, usageErrorf("--expiry must be at most %s", time.Duration(lim.MaxExpirySeconds)*time.Second)
	}
	return secs, nil
}
