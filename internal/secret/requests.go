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
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/go-chi/chi/v5"

	"github.com/crstian19/sealbox/internal/audit"
	"github.com/crstian19/sealbox/internal/blob"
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
	// MaxFileBytes bounds the plaintext size of one response file (§9, same
	// variable as for secrets: default 100 MiB).
	MaxFileBytes int64
	// MaxUploadBytes bounds the total declared padded size of one response
	// (§9, default 128 MiB).
	MaxUploadBytes int64
	// MaxFiles bounds the declared response file count (§9, default 10).
	MaxFiles int
	// ResponseWindow is how long a sender's response reservation holds the
	// request while its files are uploaded (§4.3, default 15 minutes).
	ResponseWindow time.Duration
	// TransferTimeout is the read+write deadline of one file transfer
	// (§9, 0 means the default of 10 minutes).
	TransferTimeout time.Duration
	// FirstByteTimeout is how long an upload may wait for its first byte
	// (§9, 0 means the default of 60 seconds).
	FirstByteTimeout time.Duration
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
	if c.MaxFileBytes <= 0 {
		c.MaxFileBytes = 100 << 20
	}
	if c.MaxUploadBytes <= 0 {
		c.MaxUploadBytes = 128 << 20
	}
	if c.MaxFiles <= 0 {
		c.MaxFiles = 10
	}
	if c.ResponseWindow <= 0 {
		c.ResponseWindow = store.PendingTTL
	}
	if c.TransferTimeout <= 0 {
		c.TransferTimeout = 10 * time.Minute
	}
	if c.FirstByteTimeout <= 0 {
		c.FirstByteTimeout = 60 * time.Second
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
	// File responses (§4.3): declare the files, upload each blob on the chi
	// routes (MountRequestFileRoutes), then complete. The declaration is the
	// first write of the response and returns the upload token.
	huma.Post(api, "/requests/{id}/response", h.reserveResponse, func(o *huma.Operation) {
		o.OperationID = "reserveRequestResponse"
		o.Summary = "Declare the files of a response and claim it"
	})
	huma.Get(api, "/requests/{id}/response/meta", h.responseMeta, func(o *huma.Operation) {
		o.OperationID = "requestResponseMeta"
		o.Summary = "Read the declared response file sizes before reading"
	})
	huma.Put(api, "/requests/{id}/response/complete", h.completeResponse, func(o *huma.Operation) {
		o.OperationID = "completeRequestResponse"
		o.Summary = "Complete a file response"
	})
}

// requestHandler holds the request endpoints' dependencies.
type requestHandler struct {
	st    store.RequestStore
	bs    blob.Store
	cfg   RequestConfig
	aud   audit.Auditor
	rl    ratelimit.Limiter
	rlCfg RateLimitConfig
	// Transfer deadlines of the request file routes (§9). Overridable in
	// tests so a slow-transfer test runs in milliseconds.
	TransferTimeout  time.Duration
	FirstByteTimeout time.Duration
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
// concurrent pending slot per IP, like secret creation (§9). An exempt
// network skips both.
func (h *requestHandler) reserve(ctx context.Context, _ *struct{}) (*requestReserveOutput, error) {
	if !limitsExempt(ctx, h.rlCfg.RateLimitExempt) {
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
	ipKey, idKey := h.failedKeys(ctx, id, "respond")
	if err := h.checkFailed(ctx, ipKey, idKey); err != nil {
		return nil, err
	}
	pk, err := h.st.RequestKey(ctx, id, tok)
	if err != nil {
		if countErr := h.countFailed(ctx, ipKey, idKey, err); countErr != nil {
			return nil, storeError(countErr)
		}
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
	ipKey, idKey := h.failedKeys(ctx, id, "respond")
	if err := h.checkFailed(ctx, ipKey, idKey); err != nil {
		return nil, err
	}
	if err := h.st.Respond(ctx, id, tok, envelope); err != nil {
		if countErr := h.countFailed(ctx, ipKey, idKey, err); countErr != nil {
			return nil, storeError(countErr)
		}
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
		// FileGrants carries one download grant per declared file, in
		// declaration order (§4.3). Empty for a text-only response.
		FileGrants []grantOutput `json:"file_grants"`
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

	// Per-(token, IP) read limit (§9), skipped for an exempt network, then the
	// failed-attempt counter that only counts failures. Both keys use hashes,
	// never raw ids or tokens.
	if !limitsExempt(ctx, h.rlCfg.RateLimitExempt) {
		if err := allowLimit(ctx, h.rl,
			ratelimit.ScopeKey(ratelimit.ScopeRead, ratelimit.TokenKey(tok), ratelimit.IPKey(ipFromCtx(ctx))),
			h.rlCfg.ReadPerMinute, time.Minute); err != nil {
			return nil, err
		}
	}
	ipKey, idKey := h.failedKeys(ctx, id, "read")
	if err := h.checkFailed(ctx, ipKey, idKey); err != nil {
		return nil, err
	}

	res, err := h.st.ReadResponse(ctx, id, tok)
	if err != nil {
		countErr := h.countFailed(ctx, ipKey, idKey, err)
		// §10: one event per read that reached the store, with the uniform
		// failure: the log never says whether the id, the token or the state
		// was wrong.
		if errors.Is(err, store.ErrNotFound) {
			h.emit(ctx, audit.EventRequestRead, audit.OutcomeFailure)
		}
		// A guess that could not be counted answers the backend 503, never the
		// 404 it was not counted for.
		if countErr != nil {
			return nil, storeError(countErr)
		}
		return nil, storeError(err)
	}
	h.emit(ctx, audit.EventRequestRead, audit.OutcomeSuccess)
	out := &requestReadOutput{}
	out.Body.Envelope = b64uEnc(res.Envelope)
	for _, fg := range res.FileGrants {
		out.Body.FileGrants = append(out.Body.FileGrants, grantOutput{
			Token:     b64uEnc(fg.Grant.Token),
			ExpiresAt: fg.Grant.ExpiresAt.UTC().Format(time.RFC3339),
			FileID:    b64uEnc(fg.FileID),
		})
	}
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

// failedKeys returns the two failed-attempt counter keys for an id and scope:
// the per-(id, client IP) key (limited by FailedReadsPerMinute) and the
// per-id key (limited by FailedReadsPerIDPerMinute). Senders and the requester
// use distinct scopes, so a public link holder cannot lock the requester out
// of reading the response (§5 failed attempts).
func (h *requestHandler) failedKeys(ctx context.Context, id []byte, scope string) (ipKey, idKey string) {
	ipKey = ratelimit.ScopeKey(ratelimit.ScopeFailed, ratelimit.IDKey(id), ratelimit.IPKey(ipFromCtx(ctx)), scope)
	idKey = ratelimit.ScopeKey(ratelimit.ScopeFailed, ratelimit.IDKey(id), scope)
	return ipKey, idKey
}

// checkFailed peeks both failed-attempt counters for an id, so a flood of
// wrong tokens stops before touching the store (§9). One client's guesses fill
// the per-(id, IP) counter and only block that client; the per-id counter
// bounds a distributed guesser without letting a single attacker lock the
// recipient out. The 429 is the same whether or not the id exists.
func (h *requestHandler) checkFailed(ctx context.Context, ipKey, idKey string) error {
	if h.rl == nil {
		return nil
	}
	if h.rlCfg.FailedReadsPerMinute > 0 {
		ok, retry, err := h.rl.Peek(ctx, ipKey, h.rlCfg.FailedReadsPerMinute, time.Minute)
		if err != nil {
			return storeError(err)
		}
		if !ok {
			return rateLimitError(retry)
		}
	}
	if h.rlCfg.FailedReadsPerIDPerMinute > 0 {
		ok, retry, err := h.rl.Peek(ctx, idKey, h.rlCfg.FailedReadsPerIDPerMinute, time.Minute)
		if err != nil {
			return storeError(err)
		}
		if !ok {
			return rateLimitError(retry)
		}
	}
	return nil
}

// countFailed records one failed attempt on both counters, and only one whose
// error is the uniform ErrNotFound. A counter that cannot be written is a
// backend fault, so the caller answers the uniform 503 instead of a 404 that
// was never counted.
func (h *requestHandler) countFailed(ctx context.Context, ipKey, idKey string, err error) error {
	return countFailedRead(ctx, h.rl, err, ipKey, idKey)
}

// requestDeclaredFile is one file of a response declaration (§4.3, §9).
type requestDeclaredFile struct {
	FileID     string `json:"file_id"`
	PaddedSize int    `json:"padded_size"`
}

// declaredFiles validates the files a response declares with the same §9
// bounds a secret reserve uses: count, per-file padded size and the total.
// A file response declares at least one file; a text-only response uses the
// one-call PUT instead.
func (h *requestHandler) declaredFiles(in []requestDeclaredFile) ([]store.DeclaredFile, error) {
	if len(in) == 0 {
		return nil, huma.Error400BadRequest("files must declare at least one file")
	}
	if len(in) > h.cfg.MaxFiles {
		return nil, huma.Error400BadRequest(fmt.Sprintf("too many files: max %d", h.cfg.MaxFiles))
	}
	maxBlob, err := suite1.BlobSize(h.cfg.MaxFileBytes)
	if err != nil {
		return nil, huma.Error400BadRequest("file limit out of range")
	}
	minBlob, err := suite1.BlobSize(0)
	if err != nil {
		return nil, huma.Error400BadRequest("file limit out of range")
	}
	files := make([]store.DeclaredFile, len(in))
	var total uint64
	seen := make(map[string]bool)
	for i, f := range in {
		fid, err := b64u(f.FileID)
		if err != nil || len(fid) != store.IDSize {
			return nil, huma.Error400BadRequest(fmt.Sprintf("file_id must be base64url of %d bytes", store.IDSize))
		}
		if seen[string(fid)] {
			return nil, huma.Error400BadRequest("duplicate file id")
		}
		seen[string(fid)] = true
		if int64(f.PaddedSize) < minBlob || int64(f.PaddedSize) > maxBlob {
			return nil, huma.Error400BadRequest(fmt.Sprintf("padded_size out of range: %d to %d", minBlob, maxBlob))
		}
		total += uint64(f.PaddedSize) //nolint:gosec // PaddedSize >= minBlob > 0
		files[i] = store.DeclaredFile{
			FileID:     fid,
			PaddedSize: uint64(f.PaddedSize), //nolint:gosec // validated above
		}
	}
	if total > uint64(h.cfg.MaxUploadBytes) { //nolint:gosec // MaxUploadBytes is int64 and positive
		return nil, huma.Error400BadRequest(fmt.Sprintf("total padded size exceeds %d bytes", h.cfg.MaxUploadBytes))
	}
	return files, nil
}

// requestReserveResponseInput is the JSON body of POST /api/requests/{id}/response.
type requestReserveResponseInput struct {
	ID   string `path:"id"`
	Body struct {
		Files []requestDeclaredFile `json:"files"`
	}
}

// requestReserveResponseOutput is the JSON body of a successful declaration.
type requestReserveResponseOutput struct {
	Body struct {
		UploadToken string `json:"upload_token"`
		ExpiresAt   string `json:"expires_at"`
	}
}

// reserveResponse handles POST /api/requests/{id}/response: it claims the
// response for the sender, declares the files and returns the upload token
// that authorises the blobs and the completion (§4.3). One reservation at a
// time: a second sender gets the uniform 404 until the window lapses.
func (h *requestHandler) reserveResponse(ctx context.Context, in *requestReserveResponseInput) (*requestReserveResponseOutput, error) {
	id, err := parseID(in.ID)
	if err != nil {
		return nil, storeError(err)
	}
	tok, err := h.requestToken(ctx)
	if err != nil {
		return nil, err
	}
	files, err := h.declaredFiles(in.Body.Files)
	if err != nil {
		return nil, err
	}

	ipKey, idKey := h.failedKeys(ctx, id, "respond")
	if err := h.checkFailed(ctx, ipKey, idKey); err != nil {
		return nil, err
	}

	// Upload quota (§9): a response that declares files spends their padded
	// bytes from the same per-client budget the secret flow uses, checked
	// before the reservation claims the request. An exempt network skips it,
	// and a failed attempt never spends it.
	if !limitsExempt(ctx, h.rlCfg.RateLimitExempt) {
		var total int64
		for _, f := range files {
			total += int64(f.PaddedSize) //nolint:gosec // declaredFiles bounds PaddedSize by MaxUploadBytes
		}
		key := ratelimit.ScopeKey(ratelimit.ScopeUpload, ratelimit.IPKey(ipFromCtx(ctx)))
		if err := spendBytes(ctx, h.rl, key, total, h.rlCfg.UploadBytesPerIPPerHour, time.Hour); err != nil {
			return nil, err
		}
	}
	res, err := h.st.ReserveResponse(ctx, id, tok, files, h.cfg.ResponseWindow)
	if err != nil {
		if countErr := h.countFailed(ctx, ipKey, idKey, err); countErr != nil {
			return nil, storeError(countErr)
		}
		return nil, storeError(err)
	}
	out := &requestReserveResponseOutput{}
	out.Body.UploadToken = b64uEnc(res.UploadToken)
	out.Body.ExpiresAt = res.ExpiresAt.UTC().Format(time.RFC3339)
	return out, nil
}

// requestResponseMetaOutput is the JSON body of
// GET /api/requests/{id}/response/meta (§3.6, §4.3). It carries the declared
// padded sizes so the reader can pick a sink before spending its view.
type requestResponseMetaOutput struct {
	Body struct {
		ExpiresAt string           `json:"expires_at"`
		Files     []metaFileOutput `json:"files"`
	}
}

// responseMeta handles GET /api/requests/{id}/response/meta: the read token,
// only after the response is complete. It never burns and never returns the
// envelope, a file name or a blob.
func (h *requestHandler) responseMeta(ctx context.Context, in *readInput) (*requestResponseMetaOutput, error) {
	if err := allowLimit(ctx, h.rl, ratelimit.ScopeKey(ratelimit.ScopeMeta, ratelimit.IPKey(ipFromCtx(ctx))), h.rlCfg.MetaPerMinute, time.Minute); err != nil {
		return nil, err
	}
	id, err := parseID(in.ID)
	if err != nil {
		return nil, storeError(err)
	}
	tok, err := h.requestToken(ctx)
	if err != nil {
		return nil, err
	}
	meta, err := h.st.ResponseMeta(ctx, id, tok)
	if err != nil {
		return nil, storeError(err)
	}
	out := &requestResponseMetaOutput{}
	out.Body.ExpiresAt = meta.ExpiresAt.UTC().Format(time.RFC3339)
	out.Body.Files = make([]metaFileOutput, len(meta.Files))
	for i, f := range meta.Files {
		out.Body.Files[i] = metaFileOutput{PaddedSize: int64(f.PaddedSize)} //nolint:gosec // bounded by MaxDeclaredSize
	}
	return out, nil
}

// requestCompleteResponseInput is the JSON body of
// PUT /api/requests/{id}/response/complete.
type requestCompleteResponseInput struct {
	ID   string `path:"id"`
	Body struct {
		Envelope string `json:"envelope"`
	}
}

// completeResponse handles PUT /api/requests/{id}/response/complete: the
// upload token of the reservation and every declared blob present (§4.3).
func (h *requestHandler) completeResponse(ctx context.Context, in *requestCompleteResponseInput) (*struct{}, error) {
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

	ipKey, idKey := h.failedKeys(ctx, id, "respond")
	if err := h.checkFailed(ctx, ipKey, idKey); err != nil {
		return nil, err
	}
	if err := h.st.CompleteResponse(ctx, id, tok, envelope); err != nil {
		if countErr := h.countFailed(ctx, ipKey, idKey, err); countErr != nil {
			return nil, storeError(countErr)
		}
		return nil, storeError(err)
	}
	// A response with files is answered here, like a text-only PUT (§10).
	h.emit(ctx, audit.EventRequestAnswered, audit.OutcomeSuccess)
	return nil, nil
}

// MountRequestFileRoutes registers the raw response file routes on the chi
// router (§4.3). It must be called after RegisterRequests and after the /api
// middleware (WithRequest, WithClientIP) is installed, so the routes inherit
// no-store, request-id and the uniform 404. Uploads use the response upload
// token while the response is in progress; downloads use the grants a read
// returns.
func MountRequestFileRoutes(api chi.Router, st store.RequestStore, bs blob.Store, cfg RequestConfig, rl ratelimit.Limiter, rlCfg RateLimitConfig) {
	defaults := cfg.withDefaults()
	h := &requestHandler{
		st:               st,
		bs:               bs,
		cfg:              defaults,
		rl:               rl,
		rlCfg:            rlCfg,
		TransferTimeout:  defaults.TransferTimeout,
		FirstByteTimeout: defaults.FirstByteTimeout,
	}
	api.Put("/requests/{id}/response/files/{file_id}", h.UploadResponseFile)
	api.Get("/requests/{id}/response/files/{file_id}", h.DownloadResponseFile)
}

// UploadResponseFile handles PUT
// /api/requests/{id}/response/files/{file_id}: one blob of the in-progress
// response, exact declared size, authorised by the response upload token
// (§4.3). The order of the checks matches the secret upload route.
func (h *requestHandler) UploadResponseFile(w http.ResponseWriter, req *http.Request) {
	ctx := req.Context()

	sid, err := parseID(req.PathValue("id"))
	if err != nil {
		writeUniform404(w)
		return
	}
	fid, err := parseID(req.PathValue("file_id"))
	if err != nil {
		writeUniform404(w)
		return
	}
	tok, err := tokenFromRequest(req)
	if err != nil {
		writeUniform404(w)
		return
	}

	declaredSize, err := h.st.DeclaredResponseFilePaddedSize(ctx, sid, tok, fid)
	if err != nil {
		writeUniform404(w)
		return
	}
	if req.Header.Get("Content-Type") != "application/octet-stream" {
		writeUniform400(w, "unsupported media type")
		return
	}
	if req.ContentLength != int64(declaredSize) { //nolint:gosec // declaredSize is bounded by MaxUploadBytes
		writeUniform400(w, "content-length mismatch")
		return
	}
	key, err := blob.NewKey(sid, fid)
	if err != nil {
		writeUniform404(w)
		return
	}

	rc := http.NewResponseController(w)
	var transferEnd time.Time
	if h.TransferTimeout > 0 {
		transferEnd = time.Now().Add(h.TransferTimeout)
		_ = rc.SetReadDeadline(transferEnd)
		_ = rc.SetWriteDeadline(transferEnd)
	}
	body := io.Reader(req.Body)
	if h.FirstByteTimeout > 0 {
		first := time.Now().Add(h.FirstByteTimeout)
		if transferEnd.IsZero() || first.Before(transferEnd) {
			_ = rc.SetReadDeadline(first)
			body = &firstByteReader{r: req.Body, onFirst: func() { _ = rc.SetReadDeadline(transferEnd) }}
		}
	}

	if err := h.bs.Put(ctx, key.String(), body, int64(declaredSize)); err != nil { //nolint:gosec // declaredSize bounded
		if errors.Is(err, blob.ErrSizeMismatch) {
			writeUniform400(w, "size does not match the declared size")
			return
		}
		if errors.Is(err, blob.ErrNotFound) || errors.Is(err, blob.ErrInvalid) {
			writeUniform400(w, "invalid blob input")
			return
		}
		slog.Error("request: blob put failed", "error_type", fmt.Sprintf("%T", err))
		writeUniform503(w)
		return
	}

	if err := h.st.MarkResponseFileUploaded(ctx, sid, tok, fid); err != nil {
		_ = h.bs.Delete(ctx, key.String())
		writeUniform404(w)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// DownloadResponseFile handles GET
// /api/requests/{id}/response/files/{file_id}: one response blob, authorised
// by a download grant from the read (§4.3). Range resumes follow the secret
// rules (§3.6).
func (h *requestHandler) DownloadResponseFile(w http.ResponseWriter, req *http.Request) {
	ctx := req.Context()

	sid, err := parseID(req.PathValue("id"))
	if err != nil {
		writeUniform404(w)
		return
	}
	fid, err := parseID(req.PathValue("file_id"))
	if err != nil {
		writeUniform404(w)
		return
	}
	grant, err := tokenFromRequest(req)
	if err != nil {
		writeUniform404(w)
		return
	}
	if err := h.st.RequestFileGrant(ctx, sid, fid, grant); err != nil {
		writeUniform404(w)
		return
	}
	serveBlob(w, req, h.bs, h.TransferTimeout, sid, fid)
}
