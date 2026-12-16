// Package client is the sealbox client that does not trust the JavaScript a
// server serves: every key is derived here, in Go, following the protocol spec.
//
// It holds the whole client side of the protocol: the link formats of §3.2,
// §3.7 and §4.2, the derivations of suite 1 and suite 2, the API calls of §5
// and the flows on top of them (share, open, request, respond, answer, status).
// The terminal client (internal/cli) and the MCP server (internal/mcp) are two
// surfaces over this package, so both report the same codes (codes.go).
package client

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

// rateLimitedError builds the 429 failure (§9) with the Retry-After it carries.
func rateLimitedError(retryAfter time.Duration) error {
	return newError(CodeRateLimited, retryAfter,
		fmt.Errorf("rate limited by the server: retry in %ds", retrySeconds(retryAfter)))
}

// apiError is a response the client cannot act on: a 400, 403 or 5xx.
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

// Client is the API client of one server. Every path is relative to /api and
// every token travels in the Authorization header, never in the URL (§5).
type Client struct {
	base string
	http *http.Client
	// transfers is http without the total timeout: a file has its own limits
	// (transfer.go). The three durations are fields so tests can shorten them.
	transfers   *http.Client
	stall       time.Duration
	fileTimeout time.Duration
	retryWait   time.Duration
}

// newHTTPClient builds the client both surfaces use: a total timeout, and at most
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

// New validates a server URL and returns the client of that server. The URL
// must already be resolved (the CLI resolves --server, then $SEALBOX_SERVER,
// then the link's own origin).
func New(server string, hc *http.Client) (*Client, error) {
	base, err := normalizeServer(server)
	if err != nil {
		return nil, err
	}
	if hc == nil {
		hc = newHTTPClient()
	}
	transfers := *hc
	transfers.Timeout = 0
	return &Client{
		base: base, http: hc, transfers: &transfers,
		stall: stallTimeout, fileTimeout: fileTimeout, retryWait: retryWait,
	}, nil
}

// Server is the origin every call of this client goes to.
func (c *Client) Server() string { return c.base }

// authScheme is the Authorization scheme of every sealbox token (§5).
const authScheme = "Sealbox"

// do performs one API call. body, when not nil, is sent as JSON; out, when not
// nil, receives the decoded JSON response. Every failure is mapped to one of
// the typed errors above.
func (c *Client) do(ctx context.Context, method, path string, token []byte, body, out any) error {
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
	// Every call of this client speaks JSON. The two create routes require the
	// media type even when the body is absent, so a cross-site form cannot use
	// them, and this client always declares it (§5, §9).
	req.Header.Set("Content-Type", "application/json")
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
	if err := statusError(resp, data); err != nil {
		return err
	}
	if out == nil || len(data) == 0 {
		return nil
	}
	if err := json.Unmarshal(data, out); err != nil {
		return errors.New("the server sent a response the client does not understand")
	}
	return nil
}

// statusError maps the status of a response to the typed errors above, nil for
// a 2xx. data is the body, which carries the detail of a 400.
func statusError(resp *http.Response, data []byte) error {
	switch resp.StatusCode {
	case http.StatusUnauthorized:
		return ErrLoginRequired
	case http.StatusNotFound:
		return ErrNotFound
	case http.StatusTooManyRequests:
		return rateLimitedError(parseRetryAfter(resp.Header.Get("Retry-After")))
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return apiError{status: resp.StatusCode, detail: problemDetail(data)}
	}
	return nil
}

// transportError strips the URL from a transport failure: the path carries the
// secret id and error output ends up in bug reports.
func (c *Client) transportError(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return newError(CodeUnreachable, 0, fmt.Errorf("cannot reach %s: %w", c.base, ue.Err))
	}
	return newError(CodeUnreachable, 0, fmt.Errorf("cannot reach %s: %w", c.base, err))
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

// ttlSeconds turns a duration into the whole seconds the API takes and checks
// it against the server limit: the expiry of a secret (§9) and the TTL of a
// request (§4.3) are the same rule. Zero means the server default, and flag is
// the caller's flag name, for the error message only.
func ttlSeconds(d time.Duration, maxSeconds int, flag string) (int, error) {
	if d == 0 {
		return 0, nil
	}
	if d < time.Second || d%time.Second != 0 {
		return 0, Usagef("%s must be at least 1s and a whole number of seconds", flag)
	}
	secs := int(math.Ceil(d.Seconds()))
	if maxSeconds > 0 && secs > maxSeconds {
		return 0, Usagef("%s must be at most %s", flag, time.Duration(maxSeconds)*time.Second)
	}
	return secs, nil
}

// --- Secrets (§3, §5) ------------------------------------------------------

// limits are the server limits the client validates against before it uploads (§9).
type limits struct {
	MaxTextBytes         int `json:"max_text_bytes"`
	DefaultViews         int `json:"default_views"`
	MaxViews             int `json:"max_views"`
	DefaultExpirySeconds int `json:"default_expiry_seconds"`
	MaxExpirySeconds     int `json:"max_expiry_seconds"`
	// MaxFiles is 0 on a text-only server.
	MaxFiles       int   `json:"max_files"`
	MaxFileBytes   int64 `json:"max_file_bytes"`
	MaxUploadBytes int64 `json:"max_upload_bytes"`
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
	Envelope   string `json:"envelope"`
	Srv        string `json:"srv"`
	ViewsLeft  int    `json:"views_left"`
	FileGrants []struct {
		Token  string `json:"token"`
		FileID string `json:"file_id"`
	} `json:"file_grants"`
}

// reserveBody is the optional body of POST /api/secrets (§3.1).
type reserveBody struct {
	Views             int            `json:"views,omitempty"`
	ExpirySeconds     int            `json:"expiry_seconds,omitempty"`
	MaxFailedAttempts int            `json:"max_failed_attempts,omitempty"`
	Files             []declaredFile `json:"files,omitempty"`
}

// declaredFile is one file of a reservation: the server learns its random id
// and padded size, never its name (§3.6).
type declaredFile struct {
	FileID     string `json:"file_id"`
	PaddedSize int64  `json:"padded_size"`
}

// serverLimits reads the instance limits; it creates nothing and needs no session.
func (c *Client) serverLimits(ctx context.Context) (limits, error) {
	var out limits
	err := c.do(ctx, http.MethodGet, "/limits", nil, nil, &out)
	return out, err
}

// reserveSecret creates a pending record (§3.1 step 1).
func (c *Client) reserveSecret(ctx context.Context, body reserveBody) (secretReservation, error) {
	var out secretReservation
	err := c.do(ctx, http.MethodPost, "/secrets", nil, body, &out)
	return out, err
}

// completeSecret uploads the token hashes, the metadata and the envelope
// (§3.1 steps 3 and 5).
func (c *Client) completeSecret(ctx context.Context, idText string, creatorToken []byte, body completeSecretBody) error {
	return c.do(ctx, http.MethodPut, "/secrets/"+idText, creatorToken, body, nil)
}

// secretMeta reads the public metadata with the lookup token (§5).
func (c *Client) secretMeta(ctx context.Context, idText string, lookupToken []byte) (secretMeta, error) {
	var out secretMeta
	err := c.do(ctx, http.MethodGet, "/secrets/"+idText+"/meta", lookupToken, nil, &out)
	return out, err
}

// secretRead is one spent view: the envelope, the views left, and what the
// files need: the server key share and one download grant per file id (§5).
type secretRead struct {
	envelope  []byte
	viewsLeft int
	srv       string
	grants    map[string]string
}

// readSecret spends one view and returns the envelope (§5).
func (c *Client) readSecret(ctx context.Context, idText string, readToken []byte) (secretRead, error) {
	var out readResponse
	if err := c.do(ctx, http.MethodPost, "/secrets/"+idText+"/read", readToken, nil, &out); err != nil {
		return secretRead{}, err
	}
	envelope, err := b64uDecode(out.Envelope)
	if err != nil {
		return secretRead{}, errors.New("the server sent an envelope that is not base64url")
	}
	grants := make(map[string]string, len(out.FileGrants))
	for _, g := range out.FileGrants {
		grants[g.FileID] = g.Token
	}
	return secretRead{envelope: envelope, viewsLeft: out.ViewsLeft, srv: out.Srv, grants: grants}, nil
}

// statusResponse is the answer of GET /api/secrets/{id}/status (§3.7).
type statusResponse struct {
	State       string `json:"state"`
	ViewsLeft   int    `json:"views_left"`
	ViewsTotal  int    `json:"views_total"`
	CreatedAt   string `json:"created_at"`
	ExpiresAt   string `json:"expires_at"`
	FirstReadAt string `json:"first_read_at"`
	BurnedAt    string `json:"burned_at"`
}

// status reads the receipt with the manage token (§3.7). It never returns the
// envelope, the server share or any metadata.
func (c *Client) status(ctx context.Context, idText string, manageToken []byte) (statusResponse, error) {
	var out statusResponse
	err := c.do(ctx, http.MethodGet, "/secrets/"+idText+"/status", manageToken, nil, &out)
	return out, err
}

// burn deletes the secret with the manage token (§3.7, §5).
func (c *Client) burn(ctx context.Context, idText string, manageToken []byte) error {
	return c.do(ctx, http.MethodDelete, "/secrets/"+idText, manageToken, nil, nil)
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
	Envelope   string `json:"envelope"`
	FileGrants []struct {
		Token  string `json:"token"`
		FileID string `json:"file_id"`
	} `json:"file_grants"`
}

// requestResponseMeta is the answer of
// GET /api/requests/{id}/response/meta (§5). It never burns.
type requestResponseMeta struct {
	ExpiresAt string `json:"expires_at"`
	Files     []struct {
		PaddedSize int64 `json:"padded_size"`
	} `json:"files"`
}

// responseReservation is the answer of POST /api/requests/{id}/response
// (§4.3): the upload token of the reservation and when it lapses.
type responseReservation struct {
	UploadToken string `json:"upload_token"`
	ExpiresAt   string `json:"expires_at"`
}

// responseRead is one spent request view: the envelope and one download
// grant per declared file, keyed by file id text.
type responseRead struct {
	envelope []byte
	grants   map[string]string
}

// reserveRequest creates a pending request record (§4.2).
func (c *Client) reserveRequest(ctx context.Context) (requestReservation, error) {
	var out requestReservation
	err := c.do(ctx, http.MethodPost, "/requests", nil, nil, &out)
	return out, err
}

// completeRequest publishes the public key and both token hashes (§4.2).
func (c *Client) completeRequest(ctx context.Context, idText string, creatorToken []byte, body completeRequestBody) error {
	return c.do(ctx, http.MethodPut, "/requests/"+idText, creatorToken, body, nil)
}

// requestKey fetches the X-Wing public key with the respond token (§4.2). The
// caller must verify it against the H(pk) of the public link.
func (c *Client) requestKey(ctx context.Context, idText string, respondToken []byte) ([]byte, error) {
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
func (c *Client) sendResponse(ctx context.Context, idText string, respondToken, envelope []byte) error {
	body := struct {
		Envelope string `json:"envelope"`
	}{Envelope: b64u(envelope)}
	return c.do(ctx, http.MethodPut, "/requests/"+idText+"/response", respondToken, body, nil)
}

// readResponse spends the request's single view and returns the envelope and
// the download grants of its files (§5).
func (c *Client) readResponse(ctx context.Context, idText string, readToken []byte) (responseRead, error) {
	var out requestReadResponse
	if err := c.do(ctx, http.MethodPost, "/requests/"+idText+"/read", readToken, nil, &out); err != nil {
		return responseRead{}, err
	}
	envelope, err := b64uDecode(out.Envelope)
	if err != nil {
		return responseRead{}, errors.New("the server sent an envelope that is not base64url")
	}
	grants := make(map[string]string, len(out.FileGrants))
	for _, g := range out.FileGrants {
		grants[g.FileID] = g.Token
	}
	return responseRead{envelope: envelope, grants: grants}, nil
}

// responseMeta reads the declared padded sizes of a completed response with
// the read token (§4.3). It never burns.
func (c *Client) responseMeta(ctx context.Context, idText string, readToken []byte) (requestResponseMeta, error) {
	var out requestResponseMeta
	err := c.do(ctx, http.MethodGet, "/requests/"+idText+"/response/meta", readToken, nil, &out)
	return out, err
}

// reserveResponseFiles claims a response with files and returns its upload
// token (§4.3 step 1). It is the first write of the response.
func (c *Client) reserveResponseFiles(ctx context.Context, idText string, respondToken []byte, files []declaredFile) (responseReservation, error) {
	body := struct {
		Files []declaredFile `json:"files"`
	}{Files: files}
	var out responseReservation
	err := c.do(ctx, http.MethodPost, "/requests/"+idText+"/response", respondToken, body, &out)
	return out, err
}

// completeResponse stores the response envelope and finishes a file response
// (§4.3 step 3), authorised by the upload token.
func (c *Client) completeResponse(ctx context.Context, idText string, uploadToken, envelope []byte) error {
	body := struct {
		Envelope string `json:"envelope"`
	}{Envelope: b64u(envelope)}
	return c.do(ctx, http.MethodPut, "/requests/"+idText+"/response/complete", uploadToken, body, nil)
}
