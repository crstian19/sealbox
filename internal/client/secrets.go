package client

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/crstian19/sealbox/internal/store"
	"github.com/crstian19/sealbox/internal/suite1"
)

// This file is the link flow (suite 1): share a text secret, open it once, and
// read the status of a secret with its manage link. Every derivation is the
// one of §3; nothing here trusts the server.

// PasswordFunc supplies a password when one is needed. The terminal client
// asks on /dev/tty or reads --password-file; the MCP server uses the password
// the model passed. It is never called when no password is needed, so a
// command without a password never fails on a missing terminal.
type PasswordFunc func() (string, error)

// ShareOptions is one share request.
type ShareOptions struct {
	// Text is the secret, verbatim (§3.1). With Files it is the note next to
	// them and may be empty.
	Text string
	// Files are the attachments. The caller opens and closes them.
	Files []ShareFile
	// Views is how many times the link can be opened; 0 means the server
	// default.
	Views int
	// ViewsName is the word this surface uses for the view count in a usage
	// error. Empty means "views".
	ViewsName string
	// Expiry is how long the link stays valid; 0 means the server default.
	Expiry time.Duration
	// ExpiryName is the word this surface uses for the expiry in a usage
	// error. Empty means "expiry".
	ExpiryName string
	// Protect mixes a password into the link key (§3.3), read through Password.
	Protect bool
	// Password is where a password comes from when Protect is set. nil, or a
	// function that returns ErrNoPrompt, fails before the record is reserved.
	Password PasswordFunc
	// Manage also returns the manage link (status and burn, §3.7).
	Manage bool
	// MaxFailed burns the secret after this many wrong read attempts (§5,
	// opt-in). 0 leaves it off; the server caps it at its configured maximum.
	MaxFailed int
}

// ShareResult is what one share request produced.
type ShareResult struct {
	// Link is the one-time link: https://host/s/<id>#1.<b64u(K)> (§3.2).
	Link string
	// ManageLink is the manage link, only when ShareOptions.Manage asked for
	// it. It can read the status and burn the secret, never its content.
	ManageLink string
	// ExpiresAt is when the link stops working, as the server computes it
	// (now plus the requested expiry, or its default).
	ExpiresAt time.Time
	// Views is the view count the server accepted.
	Views int
}

// Share reserves a record, encrypts the text and the files with a fresh key
// and uploads only ciphertext (§3.1). When a file fails the record is burned and
// there is no link.
func (c *Client) Share(ctx context.Context, o ShareOptions) (ShareResult, error) {
	text := o.Text
	if strings.TrimSpace(text) == "" && len(o.Files) == 0 {
		return ShareResult{}, ErrEmptySecret
	}
	lim, err := c.serverLimits(ctx)
	if err != nil {
		return ShareResult{}, err
	}
	viewsName := o.ViewsName
	if viewsName == "" {
		viewsName = "views"
	}
	expiryName := o.ExpiryName
	if expiryName == "" {
		expiryName = "expiry"
	}
	if err := validateViews(o.Views, lim, viewsName); err != nil {
		return ShareResult{}, err
	}
	expirySeconds, err := ttlSeconds(o.Expiry, lim.MaxExpirySeconds, expiryName)
	if err != nil {
		return ShareResult{}, err
	}
	if lim.MaxTextBytes > 0 && len(text) > lim.MaxTextBytes {
		return ShareResult{}, Usagef("the text is %d bytes and this server accepts at most %d", len(text), lim.MaxTextBytes)
	}
	declared, err := declareFiles(o.Files, lim)
	if err != nil {
		return ShareResult{}, err
	}
	content := suite1.Payload{Kind: suite1.KindText, Text: text}
	if len(o.Files) > 0 {
		content.Kind, content.Files = suite1.KindFiles, manifest(o.Files, declared)
	}
	payload, err := suite1.MarshalPayload(content)
	if err != nil {
		return ShareResult{}, fmt.Errorf("encode the payload: %w", err)
	}

	// A password is mixed into the root key (§3.3), so a wrong password is
	// simply a wrong read token and the server cannot test it offline. It is
	// asked before the reservation so an aborted prompt leaves no pending
	// record behind.
	desc := suite1.KDFDesc{}
	var pw []byte
	if o.Protect {
		if o.Password == nil {
			return ShareResult{}, ErrNoPrompt
		}
		pass, passErr := o.Password()
		if passErr != nil {
			return ShareResult{}, passErr
		}
		if pass == "" {
			return ShareResult{}, Usagef("the password cannot be empty")
		}
		pw = []byte(pass)
		desc = suite1.DefaultKDF(suite1.RandomBytes(suite1.SaltSize))
	}

	res, err := c.reserveSecret(ctx, reserveBody{Views: o.Views, ExpirySeconds: expirySeconds, MaxFailedAttempts: o.MaxFailed, Files: declared})
	if err != nil {
		return ShareResult{}, err
	}
	// The server counts the expiry from the reservation, and uploads take time.
	expiresAt := effectiveExpiry(o.Expiry, lim)
	shared := false
	if len(o.Files) > 0 {
		defer func() {
			if !shared {
				c.discard(ctx, res)
			}
		}()
	}
	id, err := decodeSized(res.ID, store.IDSize, "id")
	if err != nil {
		return ShareResult{}, fmt.Errorf("the server sent a bad id: %w", err)
	}
	creatorToken, err := decodeSized(res.CreatorToken, store.TokenSize, "token")
	if err != nil {
		return ShareResult{}, fmt.Errorf("the server sent a bad creator token: %w", err)
	}
	k := randomKey()
	keys, err := suite1.DeriveKeys(k, id, pw, desc)
	if err != nil {
		return ShareResult{}, fmt.Errorf("derive the keys: %w", err)
	}
	envelope, err := suite1.Seal(keys.EncKey, id, desc, payload)
	if err != nil {
		return ShareResult{}, fmt.Errorf("encrypt the secret: %w", err)
	}

	// The files go first and the envelope last, so a file that fails leaves a
	// record nobody can open.
	if len(o.Files) > 0 {
		srv, err := decodeSized(res.Srv, store.TokenSize, "server key share")
		if err != nil {
			return ShareResult{}, fmt.Errorf("the server sent a bad key share: %w", err)
		}
		up := upload{
			filesURL: c.base + "/api/secrets/" + res.ID + "/files/",
			token:    creatorToken,
			newEncryptor: func(w io.Writer, fileID []byte, size int64) (io.WriteCloser, error) {
				return suite1.NewFileEncryptor(keys.Root, srv, id, fileID, w, size)
			},
		}
		for i, f := range o.Files {
			if err := c.uploadFile(ctx, up, f, declared[i]); err != nil {
				return ShareResult{}, fmt.Errorf("nothing was shared: %q: %w", f.Name, err)
			}
		}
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
	if err := c.completeSecret(ctx, res.ID, creatorToken, body); err != nil {
		return ShareResult{}, err
	}

	shared = true
	out := ShareResult{
		Link:      secretLinkURL(c.base, res.ID, k),
		ExpiresAt: expiresAt,
		Views:     effectiveViews(o.Views, lim),
	}
	if o.Manage {
		out.ManageLink = manageLinkURL(c.base, res.ID, res.ManageToken)
	}
	return out, nil
}

// effectiveViews is the view count the server accepts for a request: the one
// asked for, or its default (§9). It mirrors what reserve does, so the caller
// can report it without another call.
func effectiveViews(views int, lim limits) int {
	if views != 0 {
		return views
	}
	return lim.DefaultViews
}

// effectiveExpiry is when the record the server just reserved expires, as the
// server computes it.
func effectiveExpiry(d time.Duration, lim limits) time.Time {
	if d == 0 {
		d = time.Duration(lim.DefaultExpirySeconds) * time.Second
	}
	return time.Now().Add(d).UTC().Truncate(time.Second)
}

// OpenOptions is one open request.
type OpenOptions struct {
	// Link is the one-time link, with its key after #.
	Link string
	// Password is where a password comes from when the secret has one. nil
	// fails a protected secret with ErrNoPrompt before it spends a view.
	Password PasswordFunc
}

// OpenResult is what one read produced.
type OpenResult struct {
	// Text is the secret, exactly as it was sealed.
	Text string
	// ViewsLeft is how many views remain after this one.
	ViewsLeft int
}

// Open reads a secret link once and decrypts it (§3.2, §6.1). It returns text
// only: a secret with files is ErrHasFiles before a view is spent (§3.6), and
// OpenToDir is what saves them.
func (c *Client) Open(ctx context.Context, o OpenOptions) (OpenResult, error) {
	t, err := c.openTarget(ctx, o.Link)
	if err != nil {
		return OpenResult{}, err
	}
	if len(t.files) > 0 {
		return OpenResult{}, ErrHasFiles
	}
	keys, err := t.unlock(o.Password)
	if err != nil {
		return OpenResult{}, err
	}
	payload, read, err := c.spendView(ctx, t, keys)
	if err != nil {
		return OpenResult{}, err
	}
	if payload.Kind != suite1.KindText {
		return OpenResult{}, ErrHasFiles
	}
	return OpenResult{Text: payload.Text, ViewsLeft: read.viewsLeft}, nil
}

// openTarget is a secret link with its public metadata: everything known
// before a view is spent.
type openTarget struct {
	link link
	desc suite1.KDFDesc
	// files are the declared padded blob sizes, in the server's words.
	files []int64
}

// openTarget parses the link and reads the metadata. The lookup token depends
// only on K, so this (and the decision to ask for a password) costs no view
// (§3.3).
func (c *Client) openTarget(ctx context.Context, link string) (openTarget, error) {
	l, err := parseSecretLink(link)
	if err != nil {
		return openTarget{}, err
	}
	if l.origin != c.base {
		return openTarget{}, ErrWrongHost
	}
	lookup, err := suite1.LookupToken(l.key, l.idBytes)
	if err != nil {
		return openTarget{}, fmt.Errorf("derive the lookup token: %w", err)
	}
	meta, err := c.secretMeta(ctx, l.id, lookup)
	if err != nil {
		return openTarget{}, err
	}
	desc, err := meta.kdfDesc()
	if err != nil {
		return openTarget{}, err
	}
	t := openTarget{link: l, desc: desc, files: make([]int64, len(meta.Files))}
	for i, f := range meta.Files {
		t.files[i] = f.PaddedSize
	}
	return t, nil
}

// unlock derives the keys, asking for the password when the secret has one.
func (t openTarget) unlock(password PasswordFunc) (suite1.Keys, error) {
	var pw []byte
	if t.desc.Set() {
		if password == nil {
			return suite1.Keys{}, ErrNoPrompt
		}
		pass, err := password()
		if err != nil {
			return suite1.Keys{}, err
		}
		if pass == "" {
			return suite1.Keys{}, Usagef("the password cannot be empty")
		}
		pw = []byte(pass)
	}
	keys, err := suite1.DeriveKeys(t.link.key, t.link.idBytes, pw, t.desc)
	if err != nil {
		return suite1.Keys{}, fmt.Errorf("derive the keys: %w", err)
	}
	return keys, nil
}

// spendView reads the secret, which costs one view, and decrypts its payload.
func (c *Client) spendView(ctx context.Context, t openTarget, keys suite1.Keys) (suite1.Payload, secretRead, error) {
	read, err := c.readSecret(ctx, t.link.id, keys.ReadToken)
	if err != nil {
		return suite1.Payload{}, secretRead{}, err
	}
	plaintext, err := suite1.Open(keys.EncKey, t.link.idBytes, t.desc, read.envelope)
	if err != nil {
		return suite1.Payload{}, secretRead{}, errors.New("the secret could not be decrypted: " +
			"the key is wrong or the ciphertext was tampered with")
	}
	payload, err := suite1.UnmarshalPayload(plaintext)
	if err != nil {
		return suite1.Payload{}, secretRead{}, errors.New("the decrypted secret is malformed")
	}
	return payload, read, nil
}

// SecretStatus is the receipt of a secret (§3.7): state, views and timestamps. It
// never carries the envelope, the server share or any metadata.
type SecretStatus struct {
	// State is the lifecycle state: pending, ready, read, burned or expired.
	State string
	// ViewsLeft is the views remaining.
	ViewsLeft int
	// ViewsTotal is the declared view count.
	ViewsTotal int
	// CreatedAt is when the record was reserved.
	CreatedAt time.Time
	// ExpiresAt is the original expiry.
	ExpiresAt time.Time
	// FirstReadAt is the first successful read, zero if unread.
	FirstReadAt time.Time
	// BurnedAt is when the record was burned, zero if not burned.
	BurnedAt time.Time
}

// Status reads the status of a secret from its manage link (§3.7). The manage
// token authorises status and burn only: this can never read the content.
func (c *Client) Status(ctx context.Context, manageLink string) (SecretStatus, error) {
	l, err := parseManageLink(manageLink)
	if err != nil {
		return SecretStatus{}, err
	}
	if l.origin != c.base {
		return SecretStatus{}, ErrWrongHost
	}
	raw, err := c.status(ctx, l.id, l.manage)
	if err != nil {
		return SecretStatus{}, err
	}
	out := SecretStatus{
		State:      raw.State,
		ViewsLeft:  raw.ViewsLeft,
		ViewsTotal: raw.ViewsTotal,
	}
	if out.CreatedAt, err = parseTime(raw.CreatedAt); err != nil {
		return SecretStatus{}, err
	}
	if out.ExpiresAt, err = parseTime(raw.ExpiresAt); err != nil {
		return SecretStatus{}, err
	}
	if out.FirstReadAt, err = parseTime(raw.FirstReadAt); err != nil {
		return SecretStatus{}, err
	}
	if out.BurnedAt, err = parseTime(raw.BurnedAt); err != nil {
		return SecretStatus{}, err
	}
	return out, nil
}

// BurnResult is what a burn can say about the secret it ended.
type BurnResult struct {
	// AlreadyRead reports whether somebody had read the secret before the burn.
	// It is nil when the server could not tell: the secret is gone either way.
	AlreadyRead *bool
}

// Burn burns a secret with its manage link (§3.7): the record, its grants and
// its tombstone are deleted at once, and the receipt keeps the burned state
// until the original expiry. It never returns the content. The server answers
// the uniform 404 for an unknown id, a wrong token or an expired receipt. Once
// the secret is burned it never returns an error: a failed look at the receipt
// must not read as a failed burn.
func (c *Client) Burn(ctx context.Context, manageLink string) (BurnResult, error) {
	l, err := parseManageLink(manageLink)
	if err != nil {
		return BurnResult{}, err
	}
	if l.origin != c.base {
		return BurnResult{}, ErrWrongHost
	}
	if err := c.burn(ctx, l.id, l.manage); err != nil {
		return BurnResult{}, err
	}
	st, err := c.Status(ctx, manageLink)
	if err != nil {
		return BurnResult{}, nil //nolint:nilerr // the burn itself succeeded
	}
	read := !st.FirstReadAt.IsZero() || st.State == "read"
	return BurnResult{AlreadyRead: &read}, nil
}

// TimeText renders a timestamp of the API contract: RFC 3339 in UTC, or "" for
// the zero time, which is how the API says "never" (not created, not read, not
// burned). It is parseTime the other way round.
func TimeText(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

// parseTime parses an RFC 3339 timestamp; the empty string is the zero time,
// which is how the API says "never" (not created, not read, not burned).
func parseTime(s string) (time.Time, error) {
	if s == "" {
		return time.Time{}, nil
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}, errors.New("the server sent a timestamp the client does not understand")
	}
	return t.UTC(), nil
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

// validateViews checks a view count against the server limits (§9). Zero means
// the server default; a limit of zero means the server did not report one.
// name is the word the caller's surface uses for the view count.
func validateViews(views int, lim limits, name string) error {
	if views == 0 {
		return nil
	}
	if views < 1 {
		return Usagef("%s must be at least 1", name)
	}
	if lim.MaxViews > 0 && views > lim.MaxViews {
		return Usagef("%s must be at most %d", name, lim.MaxViews)
	}
	return nil
}
