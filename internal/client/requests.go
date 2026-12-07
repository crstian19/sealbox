package client

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/crstian19/sealbox/internal/suite1"
	"github.com/crstian19/sealbox/internal/suite2"
)

// This file is the request-a-secret flow (suite 2): request, respond, answer.
// The private link carries the request master M and never leaves the client
// (§4.2); the server only ever holds the X-Wing public key and ciphertext.

// RequestResult is what one request produced.
type RequestResult struct {
	// PublicLink goes to whoever has the secret: https://host/r/<id>#2.<H(pk)>.<R>.
	PublicLink string
	// PrivateLink opens the answer: https://host/r/<id>/open#2.<b64u(M)>. It
	// exists nowhere else, so losing it loses the answer.
	PrivateLink string
	// ExpiresAt is when the request stops accepting answers.
	ExpiresAt time.Time
}

// Request publishes a post-quantum X-Wing public key and returns both links
// (§4.2). ttl zero means the server default (§4.3).
func (c *Client) Request(ctx context.Context, ttl time.Duration) (RequestResult, error) {
	res, err := c.reserveRequest(ctx)
	if err != nil {
		return RequestResult{}, err
	}
	ttlSeconds, err := requestTTL(ttl, res.Limits)
	if err != nil {
		return RequestResult{}, err
	}
	id, err := decodeID(res.ID)
	if err != nil {
		return RequestResult{}, fmt.Errorf("the server sent a bad id: %w", err)
	}
	creatorToken, err := decodeToken(res.CreatorToken)
	if err != nil {
		return RequestResult{}, fmt.Errorf("the server sent a bad creator token: %w", err)
	}
	m, err := randomKey()
	if err != nil {
		return RequestResult{}, err
	}
	keys, err := suite2.DeriveKeys(m, id)
	if err != nil {
		return RequestResult{}, fmt.Errorf("derive the request keys: %w", err)
	}
	readHash := suite2.TokenHash(keys.ReadToken)
	respondHash := suite2.TokenHash(keys.RespondToken)
	if err := c.completeRequest(ctx, res.ID, creatorToken, completeRequestBody{
		PK:          b64u(keys.PublicKey),
		ReadHash:    b64u(readHash[:]),
		RespondHash: b64u(respondHash[:]),
		TTLSeconds:  ttlSeconds,
	}); err != nil {
		return RequestResult{}, err
	}
	public, private, err := requestLinkURLs(c.base, res.ID, keys.HPK[:], keys.R, m)
	if err != nil {
		return RequestResult{}, err
	}
	return RequestResult{
		PublicLink:  public,
		PrivateLink: private,
		ExpiresAt:   effectiveRequestExpiry(ttl, res.Limits),
	}, nil
}

// effectiveRequestExpiry mirrors what the server does with the TTL it was
// given, so the caller can report the expiry without another call (§4.3).
func effectiveRequestExpiry(ttl time.Duration, lim requestLimits) time.Time {
	if ttl == 0 {
		ttl = time.Duration(lim.DefaultTTLSeconds) * time.Second
	}
	return time.Now().Add(ttl).UTC().Truncate(time.Second)
}

// Respond answers a public request link with a secret (§4.2, §4.3). The link's
// H(pk) is checked before anything is encrypted, and a mismatch sends nothing.
func (c *Client) Respond(ctx context.Context, publicLink, text string) error {
	if strings.TrimSpace(text) == "" {
		return Usagef("the answer is empty: pass --text, --text-file or pipe it on stdin")
	}
	l, err := parsePublicRequestLink(publicLink)
	if err != nil {
		return err
	}
	if l.origin != c.base {
		return ErrWrongHost
	}

	// R comes from the public link, so only its holders can fetch the key and
	// write the response (§4.2).
	respondToken, err := suite2.RespondToken(l.r, l.idBytes)
	if err != nil {
		return fmt.Errorf("derive the respond token: %w", err)
	}
	pk, err := c.requestKey(ctx, l.id, respondToken)
	if err != nil {
		return err
	}
	// The link carries the whole H(pk) so an attacker at the API or storage
	// layer cannot swap in its own key (§4.2): a mismatch
	// stops here and nothing is sent.
	if err := suite2.CheckKey(pk, l.hpk); err != nil {
		return ErrKeyMismatch
	}
	payload, err := suite1.MarshalPayload(suite1.Payload{Kind: suite1.KindText, Text: text})
	if err != nil {
		return fmt.Errorf("encode the payload: %w", err)
	}
	envelope, err := suite2.Seal(pk, l.r, l.idBytes, payload)
	if err != nil {
		return fmt.Errorf("encrypt the answer: %w", err)
	}
	return c.sendResponse(ctx, l.id, respondToken, envelope)
}

// Answer opens the answer of a private request link (§4.2). Reading burns the
// response: it has a single view, and the private link is the only key.
func (c *Client) Answer(ctx context.Context, privateLink string) (string, error) {
	l, err := parsePrivateRequestLink(privateLink)
	if err != nil {
		return "", err
	}
	if l.origin != c.base {
		return "", ErrWrongHost
	}
	readToken, err := suite2.RequestReadToken(l.m, l.idBytes)
	if err != nil {
		return "", fmt.Errorf("derive the read token: %w", err)
	}
	envelope, err := c.readResponse(ctx, l.id, readToken)
	if err != nil {
		return "", err
	}
	plaintext, err := suite2.Open(l.m, l.idBytes, envelope)
	if err != nil {
		return "", errors.New("the answer could not be decrypted: " +
			"the private link is wrong or the response was tampered with")
	}
	payload, err := suite1.UnmarshalPayload(plaintext)
	if err != nil {
		return "", errors.New("the decrypted answer is malformed")
	}
	if payload.Kind != suite1.KindText {
		return "", Errorf(CodeRefused, "the answer carries file attachments, which this client cannot save")
	}
	return payload.Text, nil
}

// requestTTL turns a TTL into whole seconds and checks it against the server
// limits (§4.3). Zero means the server default.
func requestTTL(d time.Duration, lim requestLimits) (int, error) {
	if d == 0 {
		return 0, nil
	}
	if d < time.Second || d%time.Second != 0 {
		return 0, Usagef("--ttl must be at least 1s and a whole number of seconds")
	}
	secs := int(math.Ceil(d.Seconds()))
	if lim.MaxTTLSeconds > 0 && secs > lim.MaxTTLSeconds {
		return 0, Usagef("--ttl must be at most %s", time.Duration(lim.MaxTTLSeconds)*time.Second)
	}
	return secs, nil
}
