package cli

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Limits of the transport layer.
const (
	// maxResponseBytes caps every API response body. The largest legal
	// response is a request envelope for the default 64 KiB text limit
	// (402 558 bytes, §9), which is 536 744 bytes once base64url encoded, and
	// the spec caps JSON bodies at 1 MiB.
	maxResponseBytes = 1 << 20
	// httpTimeout bounds one API call end to end, body included.
	httpTimeout = 30 * time.Second
	// maxRedirects is how many same-host redirects to follow.
	maxRedirects = 5
	// maxDetailLen caps a server error detail before it reaches the terminal.
	maxDetailLen = 200
)

// errNotFound is the one error every 404 maps to (§5): unknown id, wrong key,
// wrong password, expired, burned, already opened and already answered must
// stay indistinguishable, so the message is fixed and identical everywhere.
var errNotFound = errors.New("not found: the link is wrong, it expired, or it was already used")

// errLoginRequired is returned when the server only lets signed-in users
// create (§5, auth on). The CLI does not sign in.
var errLoginRequired = errors.New("this server only lets signed-in users create secrets: " +
	"share from the web UI instead (the CLI does not sign in)")

// rateLimitedError carries the Retry-After of a 429 (§9).
type rateLimitedError struct{ retryAfter time.Duration }

func (e rateLimitedError) Error() string {
	secs := int(math.Ceil(e.retryAfter.Seconds()))
	if secs < 1 {
		secs = 1
	}
	return fmt.Sprintf("rate limited by the server: retry in %ds", secs)
}

// apiError is a response the CLI cannot act on: a 400, 403 or 5xx.
type apiError struct {
	status int
	detail string
}

func (e apiError) Error() string {
	if e.detail != "" {
		return fmt.Sprintf("the server answered %d: %s", e.status, e.detail)
	}
	return fmt.Sprintf("the server answered %d", e.status)
}

// client is the API client of one server. Every path is relative to /api and
// every token travels in the Authorization header, never in the URL (§5).
type client struct {
	base string
	http *http.Client
}

// newHTTPClient builds the client the CLI uses: a total timeout, and at most
// a few redirects, none of which may leave the original host or scheme, so a
// hostile server cannot forward a token somewhere else.
func newHTTPClient() *http.Client {
	return &http.Client{
		Timeout: httpTimeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxRedirects {
				return errors.New("too many redirects")
			}
			first := via[0]
			if req.URL.Scheme != first.URL.Scheme || req.URL.Host != first.URL.Host {
				return fmt.Errorf("refusing a redirect from %s://%s to %s://%s",
					first.URL.Scheme, first.URL.Host, req.URL.Scheme, req.URL.Host)
			}
			return nil
		},
	}
}

// apiClient returns the client for one resolved server URL.
func (a *app) apiClient(server string) *client {
	hc := a.opts.Client
	if hc == nil {
		hc = newHTTPClient()
	}
	return &client{base: server, http: hc}
}

// authScheme is the Authorization scheme of every sealbox token (§5).
const authScheme = "Sealbox"

// do performs one API call. body, when not nil, is sent as JSON; out, when not
// nil, receives the decoded JSON response. Every failure is mapped to one of
// the typed errors above.
func (c *client) do(ctx context.Context, method, path string, token []byte, body, out any) error {
	var reqBody io.Reader
	if body != nil {
		payload, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("encode the request: %w", err)
		}
		reqBody = bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+"/api"+path, reqBody)
	if err != nil {
		return fmt.Errorf("build the request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != nil {
		req.Header.Set("Authorization", authScheme+" "+base64.RawURLEncoding.EncodeToString(token))
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return c.transportError(err)
	}
	defer func() { _ = resp.Body.Close() }()

	data, err := readCapped(resp.Body)
	if err != nil {
		return err
	}
	switch resp.StatusCode {
	case http.StatusUnauthorized:
		return errLoginRequired
	case http.StatusNotFound:
		return errNotFound
	case http.StatusTooManyRequests:
		return rateLimitedError{retryAfter: parseRetryAfter(resp.Header.Get("Retry-After"))}
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return apiError{status: resp.StatusCode, detail: problemDetail(data)}
	}
	if out == nil || len(data) == 0 {
		return nil
	}
	if err := json.Unmarshal(data, out); err != nil {
		return errors.New("the server sent a response the CLI does not understand")
	}
	return nil
}

// transportError strips the URL from a transport failure: the path carries the
// secret id and error output ends up in bug reports.
func (c *client) transportError(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return fmt.Errorf("cannot reach %s: %w", c.base, ue.Err)
	}
	return fmt.Errorf("cannot reach %s: %w", c.base, err)
}

// readCapped reads at most maxResponseBytes, so a hostile or broken server
// cannot exhaust memory.
func readCapped(r io.Reader) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, maxResponseBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read the server response: %w", err)
	}
	if len(b) > maxResponseBytes {
		return nil, fmt.Errorf("the server response is larger than %d bytes", maxResponseBytes)
	}
	return b, nil
}

// problemDetail extracts huma's problem+json detail (a validation message such
// as "views must be between 1 and 100") and caps its length.
func problemDetail(body []byte) string {
	var p struct {
		Title  string `json:"title"`
		Detail string `json:"detail"`
	}
	if err := json.Unmarshal(body, &p); err != nil {
		return ""
	}
	d := strings.TrimSpace(p.Detail)
	if d == "" {
		d = strings.TrimSpace(p.Title)
	}
	if len(d) > maxDetailLen {
		d = d[:maxDetailLen] + "..."
	}
	return d
}

// parseRetryAfter reads a Retry-After header in seconds.
func parseRetryAfter(v string) time.Duration {
	secs, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil || secs < 0 {
		return 0
	}
	return time.Duration(secs) * time.Second
}

// --- Secrets (§3, §5) ------------------------------------------------------

// limits are the server limits the CLI validates against before it uploads (§9).
type limits struct {
	MaxTextBytes         int `json:"max_text_bytes"`
	DefaultViews         int `json:"default_views"`
	MaxViews             int `json:"max_views"`
	DefaultExpirySeconds int `json:"default_expiry_seconds"`
	MaxExpirySeconds     int `json:"max_expiry_seconds"`
}

// secretReservation is the answer of POST /api/secrets (§3.1).
type secretReservation struct {
	ID           string `json:"id"`
	CreatorToken string `json:"creator_token"`
	ManageToken  string `json:"manage_token"`
	Srv          string `json:"srv"`
	Limits       limits `json:"limits"`
}

// kdfBody is the KDF part of a complete request and of the metadata (§3.3).
type kdfBody struct {
	MKiB uint32 `json:"m_kib"`
	T    uint32 `json:"t"`
	P    uint32 `json:"p"`
	Salt string `json:"salt"`
}

// completeSecretBody is the body of PUT /api/secrets/{id} (§3.1).
type completeSecretBody struct {
	LookupHash string   `json:"lookup_hash"`
	ReadHash   string   `json:"read_hash"`
	KDF        *kdfBody `json:"kdf,omitempty"`
	Envelope   string   `json:"envelope"`
}

// secretMeta is the answer of GET /api/secrets/{id}/meta (§5). It never burns.
type secretMeta struct {
	KDF       *kdfBody `json:"kdf"`
	ExpiresAt string   `json:"expires_at"`
	ViewsLeft int      `json:"views_left"`
	Files     []struct {
		PaddedSize int64 `json:"padded_size"`
	} `json:"files"`
}

// readResponse is the answer of POST /api/secrets/{id}/read (§5).
type readResponse struct {
	Envelope  string `json:"envelope"`
	ViewsLeft int    `json:"views_left"`
}

// reserveBody is the optional body of POST /api/secrets (§3.1).
type reserveBody struct {
	Views         int `json:"views,omitempty"`
	ExpirySeconds int `json:"expiry_seconds,omitempty"`
}

// serverLimits reads the instance limits; it creates nothing and needs no session.
func (c *client) serverLimits(ctx context.Context) (limits, error) {
	var out limits
	err := c.do(ctx, http.MethodGet, "/limits", nil, nil, &out)
	return out, err
}

// reserveSecret creates a pending record (§3.1 step 1).
func (c *client) reserveSecret(ctx context.Context, views, expirySeconds int) (secretReservation, error) {
	var out secretReservation
	err := c.do(ctx, http.MethodPost, "/secrets", nil, reserveBody{Views: views, ExpirySeconds: expirySeconds}, &out)
	return out, err
}

// completeSecret uploads the token hashes, the metadata and the envelope
// (§3.1 steps 3 and 5).
func (c *client) completeSecret(ctx context.Context, idText string, creatorToken []byte, body completeSecretBody) error {
	return c.do(ctx, http.MethodPut, "/secrets/"+idText, creatorToken, body, nil)
}

// secretMeta reads the public metadata with the lookup token (§5).
func (c *client) secretMeta(ctx context.Context, idText string, lookupToken []byte) (secretMeta, error) {
	var out secretMeta
	err := c.do(ctx, http.MethodGet, "/secrets/"+idText+"/meta", lookupToken, nil, &out)
	return out, err
}

// readSecret spends one view and returns the envelope (§5).
func (c *client) readSecret(ctx context.Context, idText string, readToken []byte) ([]byte, error) {
	var out readResponse
	if err := c.do(ctx, http.MethodPost, "/secrets/"+idText+"/read", readToken, nil, &out); err != nil {
		return nil, err
	}
	envelope, err := b64uDecode(out.Envelope)
	if err != nil {
		return nil, errors.New("the server sent an envelope that is not base64url")
	}
	return envelope, nil
}

// --- Requests (§4, §5) -----------------------------------------------------

// requestLimits are the limits the reserve response carries (§4.3, §9).
type requestLimits struct {
	DefaultTTLSeconds int `json:"default_ttl_seconds"`
	MaxTTLSeconds     int `json:"max_ttl_seconds"`
	MaxResponseBytes  int `json:"max_response_bytes"`
	MaxTextBytes      int `json:"max_text_bytes"`
}

// requestReservation is the answer of POST /api/requests (§4.1).
type requestReservation struct {
	ID           string        `json:"id"`
	CreatorToken string        `json:"creator_token"`
	Limits       requestLimits `json:"limits"`
}

// completeRequestBody is the body of PUT /api/requests/{id} (§4.2).
type completeRequestBody struct {
	PK          string `json:"pk"`
	ReadHash    string `json:"read_hash"`
	RespondHash string `json:"respond_hash"`
	TTLSeconds  int    `json:"ttl_seconds,omitempty"`
}

// requestKeyResponse is the answer of GET /api/requests/{id} (§5).
type requestKeyResponse struct {
	PK string `json:"pk"`
}

// requestReadResponse is the answer of POST /api/requests/{id}/read (§5).
type requestReadResponse struct {
	Envelope string `json:"envelope"`
}

// reserveRequest creates a pending request record (§4.2).
func (c *client) reserveRequest(ctx context.Context) (requestReservation, error) {
	var out requestReservation
	err := c.do(ctx, http.MethodPost, "/requests", nil, nil, &out)
	return out, err
}

// completeRequest publishes the public key and both token hashes (§4.2).
func (c *client) completeRequest(ctx context.Context, idText string, creatorToken []byte, body completeRequestBody) error {
	return c.do(ctx, http.MethodPut, "/requests/"+idText, creatorToken, body, nil)
}

// requestKey fetches the X-Wing public key with the respond token (§4.2). The
// caller must verify it against the H(pk) of the public link.
func (c *client) requestKey(ctx context.Context, idText string, respondToken []byte) ([]byte, error) {
	var out requestKeyResponse
	if err := c.do(ctx, http.MethodGet, "/requests/"+idText, respondToken, nil, &out); err != nil {
		return nil, err
	}
	pk, err := b64uDecode(out.PK)
	if err != nil {
		return nil, errors.New("the server sent a public key that is not base64url")
	}
	return pk, nil
}

// sendResponse uploads the first response (§4.3); later writes are not found.
func (c *client) sendResponse(ctx context.Context, idText string, respondToken, envelope []byte) error {
	body := struct {
		Envelope string `json:"envelope"`
	}{Envelope: b64u(envelope)}
	return c.do(ctx, http.MethodPut, "/requests/"+idText+"/response", respondToken, body, nil)
}

// readResponse spends the request's single view and returns the envelope (§5).
func (c *client) readResponse(ctx context.Context, idText string, readToken []byte) ([]byte, error) {
	var out requestReadResponse
	if err := c.do(ctx, http.MethodPost, "/requests/"+idText+"/read", readToken, nil, &out); err != nil {
		return nil, err
	}
	envelope, err := b64uDecode(out.Envelope)
	if err != nil {
		return nil, errors.New("the server sent an envelope that is not base64url")
	}
	return envelope, nil
}
