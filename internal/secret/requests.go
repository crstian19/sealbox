// Request-a-secret HTTP endpoints (§4, §5 of the protocol spec).
//
// The endpoints reuse the secret package's token scheme, b64u JSON fields,
// uniform 404 helper, rate-limit categories and no-store middleware, so an
// unknown id, a wrong token, an expired request and an already answered
// request are byte-identical to every other 404. The server never decrypts a
// response envelope: it only stores opaque bytes.

package secret

import (
	"context"
	"crypto/mlkem"
	"errors"
	"fmt"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/crstian19/sealbox/internal/audit"
	"github.com/crstian19/sealbox/internal/ratelimit"
	"github.com/crstian19/sealbox/internal/store"
	"github.com/crstian19/sealbox/internal/suite1"
)

// Request envelope header (§4.3): version 0x01, suite 0x02 (X-Wing).
const (
	requestEnvelopeVersion = 0x01
	requestEnvelopeSuite   = 0x02
	// requestXWingEncSize is the X-Wing encapsulation size in bytes (§4.1).
	requestXWingEncSize = 1120
	// requestEnvelopeOverhead is everything but the padded payload:
	// version (1) + suite (1) + enc (1120) + nonce (12) + tag (16).
	requestEnvelopeOverhead = 2 + requestXWingEncSize + 12 + 16
)

// RequestConfig holds the request-a-secret limits (§4, §9).
type RequestConfig struct {
	// MaxTextBytes is the plaintext text limit used to derive the default
	// MaxResponseBytes. It mirrors the secret text limit (§9).
	MaxTextBytes int
	// MaxResponseBytes bounds the decoded response envelope. Zero derives it
	// from MaxTextBytes with MaxResponseEnvelopeBytes.
	MaxResponseBytes int
	// DefaultTTL is the request lifetime when the client asks for none
	// (§4.3, 7 days).
	DefaultTTL time.Duration
	// MaxTTL bounds the TTL a client may ask for (§9).
	MaxTTL time.Duration
	// Auditor records the content-free audit events of this surface (§10).
	// Nil means the events are dropped (audit.Nop).
	Auditor audit.Auditor
}

// withDefaults fills the zero values so a partial RequestConfig in a test or
// a miswired caller still behaves like the spec.
func (c RequestConfig) withDefaults() RequestConfig {
	if c.DefaultTTL <= 0 {
		c.DefaultTTL = 7 * 24 * time.Hour
	}
	if c.MaxTTL <= 0 {
		c.MaxTTL = store.MaxExpiry
	}
	if c.DefaultTTL > c.MaxTTL {
		c.DefaultTTL = c.MaxTTL
	}
	if c.MaxResponseBytes <= 0 {
		c.MaxResponseBytes = MaxResponseEnvelopeBytes(c.MaxTextBytes)
	}
	return c
}

// MaxResponseEnvelopeBytes returns the largest legal decoded response envelope
// for a text of at most maxTextBytes (§4.3):
//
//	envelope = version(1) + suite(1) + enc(1120) + nonce(12)
//	         + PaddedLen(payload) + tag(16)
//
// The payload is {"kind":"text","text":"<text>"} JSON, whose worst case is
// 6*maxTextBytes+25 bytes (every text byte can become \uXXXX = 6 bytes and
// the wrapper is 25 bytes), exactly the bound suite 1 uses. With the default
// 64 KiB text limit, PaddedLen(393241) = 401408, so the default limit is
// 402558 bytes; the 1120 bytes over suite 1 are the X-Wing encapsulation.
func MaxResponseEnvelopeBytes(maxTextBytes int) int {
	maxPayload := 6*maxTextBytes + 25
	padded, err := suite1.PaddedLen(maxPayload)
	if err != nil {
		// PaddedLen fails only above its 1 GiB bound, which MaxTextBytes
		// cannot reach at startup; fall back to a safe upper bound.
		return requestEnvelopeOverhead + maxPayload + 256
	}
	return requestEnvelopeOverhead + padded
}

// validRequestPK reports whether pk is a well-formed X-Wing public key.
//
// X-Wing public key layout, checked against draft-ietf-hpke-pq (§4) and the
// X-Wing KEM draft: pk = pk_M || pk_X, the ML-KEM-768 encapsulation key first
// (1184 bytes) and the X25519 public key second (32 bytes), 1216 bytes total.
// Go 1.27's crypto/hpke parses it in that order: hybridKEM.NewPublicKey
// splits the first mlkem.EncapsulationKeySize768 bytes as the ML-KEM key and
// the rest as the X25519 point. Only the ML-KEM part can fail to parse:
// every 32-byte string is a syntactically valid X25519 public key.
func validRequestPK(pk []byte) bool {
	if len(pk) != store.XWingPublicKeySize {
		return false
	}
	_, err := mlkem.NewEncapsulationKey768(pk[:mlkem.EncapsulationKeySize768])
	return err == nil
}

// validRequestEnvelope reports whether envelope is a response envelope this
// instance accepts: a 0x01 0x02 header, within MaxResponseBytes (§4.3).
func validRequestEnvelope(envelope []byte, maxBytes int) error {
	if len(envelope) > maxBytes {
		return fmt.Errorf("response envelope exceeds %d bytes", maxBytes)
	}
	if len(envelope) < 2 || envelope[0] != requestEnvelopeVersion || envelope[1] != requestEnvelopeSuite {
		return errors.New("response envelope must start with 0x01 0x02")
	}
	return nil
}

// RegisterRequests adds the five /requests endpoints to api, backed by st.
// Call it after the huma API is built; the caller installs the chi middleware
// that stores the request in the context (server.New).
func RegisterRequests(api huma.API, st store.RequestStore, cfg RequestConfig, rl ratelimit.Limiter, rlCfg RateLimitConfig) {
	h := &requestHandler{st: st, cfg: cfg.withDefaults(), aud: orNop(cfg.Auditor), rl: rl, rlCfg: rlCfg}
	huma.Post(api, "/requests", h.reserve, func(o *huma.Operation) {
		o.OperationID = "reserveRequest"
		o.Summary = "Reserve a request-a-secret record"
	})
	huma.Put(api, "/requests/{id}", h.complete, func(o *huma.Operation) {
		o.OperationID = "completeRequest"
		o.Summary = "Complete a pending request with the public key"
	})
	huma.Get(api, "/requests/{id}", h.key, func(o *huma.Operation) {
		o.OperationID = "requestKey"
		o.Summary = "Read the public key with the respond token"
	})
	huma.Put(api, "/requests/{id}/response", h.respond, func(o *huma.Operation) {
		o.OperationID = "respondRequest"
		o.Summary = "Upload the first response (first write wins)"
	})
	huma.Post(api, "/requests/{id}/read", h.read, func(o *huma.Operation) {
		o.OperationID = "readRequestResponse"
		o.Summary = "Read and burn the response"
	})
}

// requestHandler holds the request endpoints' dependencies.
type requestHandler struct {
	st    store.RequestStore
	cfg   RequestConfig
	aud   audit.Auditor
	rl    ratelimit.Limiter
	rlCfg RateLimitConfig
}

// emit records one audit event (§10). A request event never carries an id, a
// token, a hash, a public key or an envelope.
func (h *requestHandler) emit(ctx context.Context, name, outcome string) {
	h.aud.Audit(ctx, audit.Event{
		Name:    name,
		Actor:   audit.ActorFromContext(ctx),
		Outcome: outcome,
	})
}

// requestReserveOutput is the JSON body of POST /api/requests.
type requestReserveOutput struct {
	Body struct {
		ID           string `json:"id"`
		CreatorToken string `json:"creator_token"`
		Limits       struct {
			DefaultTTLSeconds int `json:"default_ttl_seconds"`
			MaxTTLSeconds     int `json:"max_ttl_seconds"`
			MaxResponseBytes  int `json:"max_response_bytes"`
			MaxTextBytes      int `json:"max_text_bytes"`
		} `json:"limits"`
	}
}

// reserve handles POST /api/requests: one create limit per IP and one
// concurrent pending slot per IP, like secret creation (§9).
func (h *requestHandler) reserve(ctx context.Context, _ *struct{}) (*requestReserveOutput, error) {
	ip := ratelimit.IPKey(ipFromCtx(ctx))
	if err := allowLimit(ctx, h.rl, ratelimit.ScopeKey(ratelimit.ScopeCreate, ip), h.rlCfg.CreatePerIP, time.Hour); err != nil {
		return nil, err
	}
	if h.rl != nil && h.rlCfg.PendingPerIP > 0 {
		ok, retry, err := h.rl.Acquire(ctx, ratelimit.ScopeKey(ratelimit.ScopePending, ip), h.rlCfg.PendingPerIP, h.rlCfg.PendingTTL)
		if err != nil {
			return nil, storeError(err)
		}
		if !ok {
			return nil, rateLimitError(retry)
		}
	}

	res, err := h.st.ReserveRequest(ctx)
	if err != nil {
		return nil, storeError(err)
	}

	out := &requestReserveOutput{}
	out.Body.ID = b64uEnc(res.ID)
	out.Body.CreatorToken = b64uEnc(res.CreatorToken)
	out.Body.Limits.DefaultTTLSeconds = int(h.cfg.DefaultTTL.Seconds())
	out.Body.Limits.MaxTTLSeconds = int(h.cfg.MaxTTL.Seconds())
	out.Body.Limits.MaxResponseBytes = h.cfg.MaxResponseBytes
	out.Body.Limits.MaxTextBytes = h.cfg.MaxTextBytes
	// §10: the request exists now; the event carries no id and no token.
	h.emit(ctx, audit.EventRequestCreated, audit.OutcomeSuccess)
	return out, nil
}

// requestCompleteInput is the JSON body of PUT /api/requests/{id}.
type requestCompleteInput struct {
	ID   string `path:"id"`
	Body struct {
		PK          string `json:"pk"`
		ReadHash    string `json:"read_hash"`
		RespondHash string `json:"respond_hash"`
		TTLSeconds  int    `json:"ttl_seconds,omitempty"`
	}
}

// complete handles PUT /api/requests/{id}: the creator token, while pending.
func (h *requestHandler) complete(ctx context.Context, in *requestCompleteInput) (*struct{}, error) {
	id, err := parseID(in.ID)
	if err != nil {
		return nil, storeError(err)
	}
	r := requestFromCtx(ctx)
	if r == nil {
		return nil, storeError(store.ErrNotFound)
	}
	tok, err := tokenFromRequest(r)
	if err != nil {
		return nil, storeError(err)
	}

	pk, err := b64u(in.Body.PK)
	if err != nil || !validRequestPK(pk) {
		return nil, huma.Error400BadRequest(fmt.Sprintf("pk must be base64url of a %d-byte X-Wing public key", store.XWingPublicKeySize))
	}
	readHash, err := b64u(in.Body.ReadHash)
	if err != nil || len(readHash) != 32 {
		return nil, huma.Error400BadRequest("read_hash must be base64url of 32 bytes")
	}
	respondHash, err := b64u(in.Body.RespondHash)
	if err != nil || len(respondHash) != 32 {
		return nil, huma.Error400BadRequest("respond_hash must be base64url of 32 bytes")
	}

	ttl := h.cfg.DefaultTTL
	if in.Body.TTLSeconds != 0 {
		if in.Body.TTLSeconds < 1 || in.Body.TTLSeconds > int(h.cfg.MaxTTL.Seconds()) {
			return nil, huma.Error400BadRequest(fmt.Sprintf("ttl_seconds must be between 1 and %d", int(h.cfg.MaxTTL.Seconds())))
		}
		ttl = time.Duration(in.Body.TTLSeconds) * time.Second
	}

	if err := h.st.CompleteRequest(ctx, id, tok, store.RequestCompletion{
		PK:          pk,
		ReadHash:    readHash,
		RespondHash: respondHash,
		TTL:         ttl,
	}); err != nil {
		return nil, storeError(err)
	}
	// The reservation is no longer pending: free its slot in the per-IP
	// quota, as the secret complete handler does.
	if h.rl != nil {
		_ = h.rl.Release(ctx, ratelimit.ScopeKey(ratelimit.ScopePending, ratelimit.IPKey(ipFromCtx(ctx))))
	}
	return nil, nil
}

// requestKeyOutput is the JSON body of GET /api/requests/{id}.
type requestKeyOutput struct {
	Body struct {
		PK string `json:"pk"`
	}
}

// key handles GET /api/requests/{id}: the respond token, only while open.
func (h *requestHandler) key(ctx context.Context, in *readInput) (*requestKeyOutput, error) {
	id, err := parseID(in.ID)
	if err != nil {
		return nil, storeError(err)
	}
	tok, err := h.requestToken(ctx)
	if err != nil {
		return nil, err
	}

	// Senders (public link) and the requester (private link) fail into
	// separate counters, so a public link holder cannot lock the requester
	// out of reading the response (§5 failed attempts).
	failedKey := ratelimit.ScopeKey(ratelimit.ScopeFailed, ratelimit.IDKey(id), "respond")
	if err := h.checkFailed(ctx, failedKey); err != nil {
		return nil, err
	}
	pk, err := h.st.RequestKey(ctx, id, tok)
	if err != nil {
		h.countFailed(ctx, failedKey, err)
		return nil, storeError(err)
	}
	out := &requestKeyOutput{}
	out.Body.PK = b64uEnc(pk)
	return out, nil
}

// requestRespondInput is the JSON body of PUT /api/requests/{id}/response.
type requestRespondInput struct {
	ID   string `path:"id"`
	Body struct {
		Envelope string `json:"envelope"`
	}
}

// respond handles PUT /api/requests/{id}/response: first write wins.
func (h *requestHandler) respond(ctx context.Context, in *requestRespondInput) (*struct{}, error) {
	id, err := parseID(in.ID)
	if err != nil {
		return nil, storeError(err)
	}
	tok, err := h.requestToken(ctx)
	if err != nil {
		return nil, err
	}

	envelope, err := b64u(in.Body.Envelope)
	if err != nil {
		return nil, huma.Error400BadRequest("envelope must be base64url")
	}
	if err := validRequestEnvelope(envelope, h.cfg.MaxResponseBytes); err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}

	// Senders (public link) and the requester (private link) fail into
	// separate counters, so a public link holder cannot lock the requester
	// out of reading the response (§5 failed attempts).
	failedKey := ratelimit.ScopeKey(ratelimit.ScopeFailed, ratelimit.IDKey(id), "respond")
	if err := h.checkFailed(ctx, failedKey); err != nil {
		return nil, err
	}
	if err := h.st.Respond(ctx, id, tok, envelope); err != nil {
		h.countFailed(ctx, failedKey, err)
		return nil, storeError(err)
	}
	// §10: the first response landed. A later attempt is a failed guess and
	// stays out of the audit log.
	h.emit(ctx, audit.EventRequestAnswered, audit.OutcomeSuccess)
	return nil, nil
}

// requestReadOutput is the JSON body of POST /api/requests/{id}/read.
type requestReadOutput struct {
	Body struct {
		Envelope string `json:"envelope"`
	}
}

// read handles POST /api/requests/{id}/read: the read token, one view.
func (h *requestHandler) read(ctx context.Context, in *readInput) (*requestReadOutput, error) {
	id, err := parseID(in.ID)
	if err != nil {
		return nil, storeError(err)
	}
	tok, err := h.requestToken(ctx)
	if err != nil {
		return nil, err
	}

	// Per-(token, IP) read limit (§9), then the failed-attempt counter that
	// only counts failures. Both keys use hashes, never raw ids or tokens.
	if err := allowLimit(ctx, h.rl,
		ratelimit.ScopeKey(ratelimit.ScopeRead, ratelimit.TokenKey(tok), ratelimit.IPKey(ipFromCtx(ctx))),
		h.rlCfg.ReadPerMinute, time.Minute); err != nil {
		return nil, err
	}
	failedKey := ratelimit.ScopeKey(ratelimit.ScopeFailed, ratelimit.IDKey(id), "read")
	if err := h.checkFailed(ctx, failedKey); err != nil {
		return nil, err
	}

	envelope, err := h.st.ReadResponse(ctx, id, tok)
	if err != nil {
		h.countFailed(ctx, failedKey, err)
		// §10: one event per read that reached the store, with the uniform
		// failure: the log never says whether the id, the token or the state
		// was wrong.
		if errors.Is(err, store.ErrNotFound) {
			h.emit(ctx, audit.EventRequestRead, audit.OutcomeFailure)
		}
		return nil, storeError(err)
	}
	h.emit(ctx, audit.EventRequestRead, audit.OutcomeSuccess)
	out := &requestReadOutput{}
	out.Body.Envelope = b64uEnc(envelope)
	return out, nil
}

// requestToken extracts the Authorization token for a request route. A
// missing or malformed header is the uniform ErrNotFound, never a 401: the
// request flow has no session, only capabilities.
func (h *requestHandler) requestToken(ctx context.Context) ([]byte, error) {
	r := requestFromCtx(ctx)
	if r == nil {
		return nil, storeError(store.ErrNotFound)
	}
	tok, err := tokenFromRequest(r)
	if err != nil {
		return nil, storeError(err)
	}
	return tok, nil
}

// checkFailed peeks the failed-attempt counter for an id, so a flood of wrong
// tokens stops before touching the store (§9). The 429 is the same whether or
// not the id exists.
func (h *requestHandler) checkFailed(ctx context.Context, key string) error {
	if h.rl == nil || h.rlCfg.FailedReadsPerMinute <= 0 {
		return nil
	}
	ok, retry, err := h.rl.Peek(ctx, key, h.rlCfg.FailedReadsPerMinute, time.Minute)
	if err != nil {
		return storeError(err)
	}
	if !ok {
		return rateLimitError(retry)
	}
	return nil
}

// countFailed records one failed attempt, and only one whose error is the
// uniform ErrNotFound.
func (h *requestHandler) countFailed(ctx context.Context, key string, err error) {
	if h.rl == nil || !errors.Is(err, store.ErrNotFound) {
		return
	}
	_ = h.rl.Hit(ctx, key, time.Minute)
}
