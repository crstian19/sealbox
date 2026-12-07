package cli

import (
	"errors"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/crstian19/sealbox/internal/suite1"
)

// openCmd opens a secret link once and prints the text (§3.2, §6.1).
func (a *app) openCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "open <link>",
		Short: "Open a secret link once and print its text",
		Long: `open reads the public metadata, asks for the password when the secret has
one, spends one view and prints the text on stdout. Nothing else is written
to stdout, so it pipes:

  sealbox-cli open "$link" > secret.txt

A password is asked on the terminal without echo. A wrong password does not
burn the secret: it only produces the same "not found" as a wrong key.`,
		Args: linkArg("open"),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.open(cmd, args[0])
		},
	}
}

// open runs the read side of the link flow for a text secret.
func (a *app) open(cmd *cobra.Command, raw string) error {
	ctx := cmd.Context()
	l, err := parseSecretLink(raw)
	if err != nil {
		return err
	}
	server, err := a.serverURL(l.origin)
	if err != nil {
		return err
	}
	cl := a.apiClient(server)

	// The lookup token depends only on K, so the metadata (and the decision to
	// ask for a password) costs no view (§3.3).
	lookup, err := suite1.LookupToken(l.key, l.idBytes)
	if err != nil {
		return fmt.Errorf("derive the lookup token: %w", err)
	}
	meta, err := cl.secretMeta(ctx, l.id, lookup)
	if err != nil {
		return err
	}
	desc, err := meta.kdfDesc()
	if err != nil {
		return err
	}
	// Text secrets only: attachments need a file sink the CLI does not have,
	// and refusing before `read` spends no view (§3.6).
	if len(meta.Files) > 0 {
		return errors.New("this secret has file attachments: open the link in a web browser")
	}
	var pw []byte
	if desc.Set() {
		pass, passErr := a.password("Password: ")
		if passErr != nil {
			return passErr
		}
		pw = []byte(pass)
	}
	keys, err := suite1.DeriveKeys(l.key, l.idBytes, pw, desc)
	if err != nil {
		return fmt.Errorf("derive the keys: %w", err)
	}
	envelope, err := cl.readSecret(ctx, l.id, keys.ReadToken)
	if err != nil {
		return err
	}
	plaintext, err := suite1.Open(keys.EncKey, l.idBytes, desc, envelope)
	if err != nil {
		return errors.New("the secret could not be decrypted: the key is wrong or the ciphertext was tampered with")
	}
	payload, err := suite1.UnmarshalPayload(plaintext)
	if err != nil {
		return errors.New("the decrypted secret is malformed")
	}
	if payload.Kind != suite1.KindText {
		return errors.New("this secret has file attachments: open the link in a web browser")
	}
	if err := writeText(cmd.OutOrStdout(), payload.Text); err != nil {
		return fmt.Errorf("write the secret: %w", err)
	}
	return nil
}

// kdfDesc turns the metadata KDF description into a suite1 one and validates
// it before any expensive work, so a malicious server cannot exhaust memory
// (§3.3).
func (m secretMeta) kdfDesc() (suite1.KDFDesc, error) {
	if m.KDF == nil {
		return suite1.KDFDesc{}, nil
	}
	salt, err := b64uDecode(m.KDF.Salt)
	if err != nil {
		return suite1.KDFDesc{}, errors.New("the server sent invalid Argon2 metadata")
	}
	d := suite1.KDFDesc{
		MemoryKiB: m.KDF.MKiB,
		Time:      m.KDF.T,
		Threads:   m.KDF.P,
		Salt:      salt,
	}
	if err := d.Validate(); err != nil {
		return suite1.KDFDesc{}, fmt.Errorf("the server sent Argon2 parameters outside the accepted range: %w", err)
	}
	return d, nil
}
