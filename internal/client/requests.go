package client

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/crstian19/sealbox/internal/store"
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

// RequestOptions is one request creation.
type RequestOptions struct {
	// TTL is how long the request stays open; 0 means the server default
	// (§4.3).
	TTL time.Duration
	// TTLName is the word this surface uses for the TTL in a usage error.
	// Empty means "ttl".
	TTLName string
}

// Request publishes a post-quantum X-Wing public key and returns both links
// (§4.2).
func (c *Client) Request(ctx context.Context, o RequestOptions) (RequestResult, error) {
	res, err := c.reserveRequest(ctx)
	if err != nil {
		return RequestResult{}, err
	}
	ttlName := o.TTLName
	if ttlName == "" {
		ttlName = "ttl"
	}
	ttlSeconds, err := ttlSeconds(o.TTL, res.Limits.MaxTTLSeconds, ttlName)
	if err != nil {
		return RequestResult{}, err
	}
	id, err := decodeSized(res.ID, store.IDSize, "id")
	if err != nil {
		return RequestResult{}, fmt.Errorf("the server sent a bad id: %w", err)
	}
	creatorToken, err := decodeSized(res.CreatorToken, store.TokenSize, "token")
	if err != nil {
		return RequestResult{}, fmt.Errorf("the server sent a bad creator token: %w", err)
	}
	m := randomKey()
	keys, err := suite2.DeriveKeys(m, id)
	if err != nil {
		return RequestResult{}, fmt.Errorf("derive the request keys: %w", err)
	}
	readHash := suite1.TokenHash(keys.ReadToken)
	respondHash := suite1.TokenHash(keys.RespondToken)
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
		ExpiresAt:   effectiveRequestExpiry(o.TTL, res.Limits),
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
		return ErrEmptyAnswer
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
		if errors.Is(err, ErrNotFound) {
			return "", newError(CodeNotFound, 0,
				fmt.Errorf("%w, or nobody has answered yet: try again later", ErrNotFound))
		}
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
