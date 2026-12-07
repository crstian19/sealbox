package cli

import (
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/crstian19/sealbox/internal/suite1"
	"github.com/crstian19/sealbox/internal/suite2"
)

// respondCmd answers a public request link (§4.2, §4.3).
func (a *app) respondCmd() *cobra.Command {
	var text string
	cmd := &cobra.Command{
		Use:   "respond <public link>",
		Short: "Answer a request with a secret, from its public link",
		Long: `respond fetches the requester's X-Wing public key, checks it against the
H(pk) carried by the public link, encrypts the answer with HPKE (X-Wing) and
uploads it. If H(pk) does not match, nothing is sent.

The answer is read from stdin, verbatim, or from --text. Only the first
response is accepted: later attempts are not found.`,
		Args: linkArg("respond"),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.respond(cmd, args[0], text)
		},
	}
	cmd.Flags().StringVar(&text, "text", "", "the answer (default: read stdin, verbatim)")
	return cmd
}

// respond runs the sender side of suite 2.
func (a *app) respond(cmd *cobra.Command, raw, textFlag string) error {
	ctx := cmd.Context()
	l, err := parsePublicRequestLink(raw)
	if err != nil {
		return err
	}
	text, err := a.readText(cmd, textFlag)
	if err != nil {
		return err
	}
	if strings.TrimSpace(text) == "" {
		return usageErrorf("the answer is empty: pass --text or pipe it on stdin")
	}
	server, err := a.serverURL(l.origin)
	if err != nil {
		return err
	}
	cl := a.apiClient(server)

	// R comes from the public link, so only its holders can fetch the key and
	// write the response (§4.2).
	respondToken, err := suite2.RespondToken(l.r, l.idBytes)
	if err != nil {
		return fmt.Errorf("derive the respond token: %w", err)
	}
	pk, err := cl.requestKey(ctx, l.id, respondToken)
	if err != nil {
		return err
	}
	// The link carries the whole H(pk) so an attacker at the API or storage
	// layer cannot swap in its own key (§4.2). A mismatch
	// stops here: nothing is sent.
	if err := suite2.CheckKey(pk, l.hpk); err != nil {
		return errors.New("the request link does not match the key the server returned " +
			"(H(pk) mismatch): refusing to send the answer")
	}
	payload, err := suite1.MarshalPayload(suite1.Payload{Kind: suite1.KindText, Text: text})
	if err != nil {
		return fmt.Errorf("encode the payload: %w", err)
	}
	envelope, err := suite2.Seal(pk, l.r, l.idBytes, payload)
	if err != nil {
		return fmt.Errorf("encrypt the answer: %w", err)
	}
	if err := cl.sendResponse(ctx, l.id, respondToken, envelope); err != nil {
		return err
	}
	if err := line(cmd.ErrOrStderr(), "Response sent. The requester can read it once."); err != nil {
		return fmt.Errorf("write the confirmation: %w", err)
	}
	return nil
}

// answerCmd reads the answer of a private request link (§4.2).
func (a *app) answerCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "answer <private link>",
		Short: "Open the answer of your request, from its private link",
		Long: `answer reads the response of your request, decrypts it and prints the text on
stdout. Reading burns the response: it has a single view, and the private link
is the only key that opens it.`,
		Args: linkArg("answer"),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.answer(cmd, args[0])
		},
	}
}

// answer runs the reader side of suite 2.
func (a *app) answer(cmd *cobra.Command, raw string) error {
	ctx := cmd.Context()
	l, err := parsePrivateRequestLink(raw)
	if err != nil {
		return err
	}
	server, err := a.serverURL(l.origin)
	if err != nil {
		return err
	}
	cl := a.apiClient(server)
	readToken, err := suite2.RequestReadToken(l.m, l.idBytes)
	if err != nil {
		return fmt.Errorf("derive the read token: %w", err)
	}
	envelope, err := cl.readResponse(ctx, l.id, readToken)
	if err != nil {
		return err
	}
	plaintext, err := suite2.Open(l.m, l.idBytes, envelope)
	if err != nil {
		return errors.New("the answer could not be decrypted: the private link is wrong or the response was tampered with")
	}
	payload, err := suite1.UnmarshalPayload(plaintext)
	if err != nil {
		return errors.New("the decrypted answer is malformed")
	}
	if payload.Kind != suite1.KindText {
		return errors.New("the answer carries file attachments, which the CLI cannot save")
	}
	if err := writeText(cmd.OutOrStdout(), payload.Text); err != nil {
		return fmt.Errorf("write the answer: %w", err)
	}
	return nil
}
