// Request-a-secret HTTP endpoints (§4, §5 of the protocol spec).
//
// The endpoints reuse the secret package's token scheme, b64u JSON fields,
// uniform 404 helper, rate-limit categories and no-store middleware, so an
// unknown id, a wrong token, an expired request and an already answered
// request are byte-identical to every other 404. The server never decrypts a
// response envelope: it only stores opaque bytes.

package secret

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/go-chi/chi/v5"

	"github.com/crstian19/sealbox/internal/audit"
	"github.com/crstian19/sealbox/internal/blob"
	"github.com/crstian19/sealbox/internal/ratelimit"
	"github.com/crstian19/sealbox/internal/store"
	"github.com/crstian19/sealbox/internal/suite2"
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
	// MaxTextBytes is the plaintext text limit, which also derives the
	// response envelope cap with MaxResponseEnvelopeBytes (§9).
	MaxTextBytes int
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
	// TransferTimeout is the read+write deadline of one file transfer
	// (§9, 0 means the default of 10 minutes).
	TransferTimeout time.Duration
	// StallTimeout is how long an upload may wait for its next uploadStep bytes
	// (§9, 0 means the default of 30 seconds).
	StallTimeout time.Duration
}

// DefaultRequestTTL is the request lifetime when the client asks for none
// (§4.3).
const DefaultRequestTTL = 7 * 24 * time.Hour

// MaxResponseEnvelopeBytes returns the largest legal decoded response envelope
// (§4.3): the same payload bound a secret uses (see envelopeLen) plus the
// 1120-byte X-Wing encapsulation. With the default limits (64 KiB of text, 10
// files) the cap is 144510 bytes.
func MaxResponseEnvelopeBytes(maxTextBytes, maxFiles int) int {
	return envelopeLen(maxTextBytes, maxFiles, requestEnvelopeOverhead)
}

// maxRecordBytes is the most one response may declare: its files and the room
// for its envelope.
func (c RequestConfig) maxRecordBytes() int64 {
	return c.MaxUploadBytes + int64(MaxResponseEnvelopeBytes(c.MaxTextBytes, c.MaxFiles))
}

// validRequestPK reports whether pk is a well-formed X-Wing public key: the
// same check the client makes before it seals a response (§4.2).
func validRequestPK(pk []byte) bool {
	return suite2.ValidatePublicKey(pk) == nil
}

// validRequestEnvelope reports whether envelope is a response envelope this
// instance accepts: a 0x01 0x02 header, within the derived response cap (§4.3).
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
// Call it after the huma API is built; the caller installs WithClientIP
// (server.New).
func RegisterRequests(api huma.API, st store.RequestStore, cfg RequestConfig, rl ratelimit.Limiter, rlCfg RateLimitConfig) {
	h := &requestHandler{st: st, cfg: cfg, aud: orNop(cfg.Auditor), rl: rl, rlCfg: rlCfg}
	huma.Post(api, "/requests", h.reserve, func(o *huma.Operation) {
		o.OperationID = "reserveRequest"
		o.Summary = "Reserve a request-a-secret record"
		o.Middlewares = requireJSONMediaType(api)
	})
	huma.Put(api, "/requests/{id}", h.complete, func(o *huma.Operation) {
		o.OperationID = "completeRequest"
		o.Summary = "Complete a pending request with the public key"
		o.MaxBodyBytes = smallBody
		o.Middlewares = huma.Middlewares{guardBody(api, rl, rlCfg, true)}
	})
	huma.Get(api, "/requests/{id}", h.key, func(o *huma.Operation) {
		o.OperationID = "requestKey"
		o.Summary = "Read the public key with the respond token"
	})
	huma.Put(api, "/requests/{id}/response", h.respond, func(o *huma.Operation) {
		o.OperationID = "respondRequest"
		o.Summary = "Upload the first response (first write wins)"
		o.MaxBodyBytes = envelopeBody(MaxResponseEnvelopeBytes(cfg.MaxTextBytes, cfg.MaxFiles))
		o.Middlewares = huma.Middlewares{guardBody(api, rl, rlCfg, true)}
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
		o.MaxBodyBytes = smallBody
		o.Middlewares = huma.Middlewares{guardBody(api, rl, rlCfg, true)}
	})
	huma.Get(api, "/requests/{id}/response/meta", h.responseMeta, func(o *huma.Operation) {
		o.OperationID = "requestResponseMeta"
		o.Summary = "Read the declared response file sizes before reading"
	})
	huma.Put(api, "/requests/{id}/response/complete", h.completeResponse, func(o *huma.Operation) {
		o.OperationID = "completeRequestResponse"
		o.Summary = "Complete a file response"
		o.MaxBodyBytes = envelopeBody(MaxResponseEnvelopeBytes(cfg.MaxTextBytes, cfg.MaxFiles))
		o.Middlewares = huma.Middlewares{guardBody(api, rl, rlCfg, true)}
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
	if err := createQuota(ctx, h.rl, h.rlCfg); err != nil {
		return nil, err
	}

	res, err := h.st.ReserveRequest(ctx)
	if err != nil {
		releasePending(ctx, h.rl)
		return nil, storeError(err)
	}

	out := &requestReserveOutput{}
	out.Body.ID = b64uEnc(res.ID)
	out.Body.CreatorToken = b64uEnc(res.CreatorToken)
	out.Body.Limits.DefaultTTLSeconds = int(DefaultRequestTTL.Seconds())
	out.Body.Limits.MaxTTLSeconds = int(h.cfg.MaxTTL.Seconds())
	out.Body.Limits.MaxResponseBytes = MaxResponseEnvelopeBytes(h.cfg.MaxTextBytes, h.cfg.MaxFiles)
	out.Body.Limits.MaxTextBytes = h.cfg.MaxTextBytes
	// §10: the request exists now; the event carries no id and no token.
	h.emit(ctx, audit.EventRequestCreated, audit.OutcomeSuccess)
	return out, nil
}

// requestCompleteInput is the JSON body of PUT /api/requests/{id}.
type requestCompleteInput struct {
	ID            string `path:"id"`
	Authorization string `header:"Authorization" required:"false"`
	Body          struct {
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
	tok, err := tokenFromHeader(in.Authorization)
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

	ttl := DefaultRequestTTL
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
	releasePending(ctx, h.rl)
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
	tok, err := tokenFromHeader(in.Authorization)
	if err != nil {
		return nil, storeError(err)
	}

	// Senders (public link) and the requester (private link) fail into
	// separate counters, so a public link holder cannot lock the requester
	// out of reading the response (§5 failed attempts). The per-id ceiling is
	// applied on the failure path only, so the right token always answers.
	ipKey, idKey := failedKeys(ctx, id, "respond")
	if err := checkClientFailed(ctx, h.rl, h.rlCfg, ipKey); err != nil {
		return nil, err
	}
	pk, err := h.st.RequestKey(ctx, id, tok)
	if err != nil {
		return nil, failedRead(ctx, h.rl, h.rlCfg, err, ipKey, idKey)
	}
	out := &requestKeyOutput{}
	out.Body.PK = b64uEnc(pk)
	return out, nil
}

// requestRespondInput is the JSON body of PUT /api/requests/{id}/response.
type requestRespondInput struct {
	ID            string `path:"id"`
	Authorization string `header:"Authorization" required:"false"`
	Body          struct {
		Envelope string `json:"envelope"`
	}
}

// respond handles PUT /api/requests/{id}/response: first write wins.
func (h *requestHandler) respond(ctx context.Context, in *requestRespondInput) (*struct{}, error) {
	id, err := parseID(in.ID)
	if err != nil {
		return nil, storeError(err)
	}
	tok, err := tokenFromHeader(in.Authorization)
	if err != nil {
		return nil, storeError(err)
	}

	envelope, err := b64u(in.Body.Envelope)
	if err != nil {
		return nil, huma.Error400BadRequest("envelope must be base64url")
	}
	if err := validRequestEnvelope(envelope, MaxResponseEnvelopeBytes(h.cfg.MaxTextBytes, h.cfg.MaxFiles)); err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}

	// Senders (public link) and the requester (private link) fail into
	// separate counters, so a public link holder cannot lock the requester
	// out of reading the response (§5 failed attempts). The per-id ceiling is
	// applied on the failure path only, so the right token always answers.
	ipKey, idKey := failedKeys(ctx, id, "respond")
	if err := checkClientFailed(ctx, h.rl, h.rlCfg, ipKey); err != nil {
		return nil, err
	}
	// The envelope spends the sender's hourly byte budget, like a file (§9).
	if err := spendUpload(ctx, h.rl, h.rlCfg, int64(len(envelope))); err != nil {
		return nil, err
	}
	if err := h.st.Respond(ctx, id, tok, envelope); err != nil {
		return nil, failedRead(ctx, h.rl, h.rlCfg, err, ipKey, idKey)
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
	tok, err := tokenFromHeader(in.Authorization)
	if err != nil {
		return nil, storeError(err)
	}

	// Per-(token, IP) read limit (§9), skipped for an exempt network, then the
	// failed-attempt counter that only counts failures. Both keys use hashes,
	// never raw ids or tokens.
	if !limitsExempt(ctx, h.rlCfg.RateLimitExempt) {
		if err := allowReadLimit(ctx, h.rl,
			ratelimit.ScopeKey(ratelimit.ScopeRead, ratelimit.TokenKey(tok), ratelimit.IPKey(ipFromCtx(ctx))),
			h.rlCfg.ReadPerMinute); err != nil {
			return nil, err
		}
	}
	ipKey, idKey := failedKeys(ctx, id, "read")
	if err := checkClientFailed(ctx, h.rl, h.rlCfg, ipKey); err != nil {
		return nil, err
	}

	res, err := h.st.ReadResponse(ctx, id, tok)
	if err != nil {
		// §10: one event per read that reached the store, with the uniform
		// failure: the log never says whether the id, the token or the state
		// was wrong.
		if errors.Is(err, store.ErrNotFound) {
			h.emit(ctx, audit.EventRequestRead, audit.OutcomeFailure)
		}
		// A guess that could not be counted answers the backend 503, never the
		// 404 it was not counted for, and the per-id ceiling turns a
		// counted failure into the uniform 429 (failedRead).
		return nil, failedRead(ctx, h.rl, h.rlCfg, err, ipKey, idKey)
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

// requestReserveResponseInput is the JSON body of POST /api/requests/{id}/response.
type requestReserveResponseInput struct {
	ID            string `path:"id"`
	Authorization string `header:"Authorization" required:"false"`
	Body          struct {
		Files []declaredFile `json:"files"`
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
	tok, err := tokenFromHeader(in.Authorization)
	if err != nil {
		return nil, storeError(err)
	}
	// A file response declares at least one file; a text-only response uses
	// the one-call PUT instead.
	if len(in.Body.Files) == 0 {
		return nil, huma.Error400BadRequest("files must declare at least one file")
	}
	files, total, err := validateDeclaredFiles(in.Body.Files, h.cfg.MaxFiles, h.cfg.MaxFileBytes, h.cfg.MaxUploadBytes)
	if err != nil {
		return nil, err
	}

	ipKey, idKey := failedKeys(ctx, id, "respond")
	if err := checkClientFailed(ctx, h.rl, h.rlCfg, ipKey); err != nil {
		return nil, err
	}

	// Upload quota (§9): a response that declares files spends their padded
	// bytes and the largest envelope from the same per-client budget the secret
	// flow uses, checked
	// before the reservation claims the request. An exempt network skips it,
	// and a failed attempt never spends it.
	envelopeRoom := uint64(MaxResponseEnvelopeBytes(h.cfg.MaxTextBytes, h.cfg.MaxFiles)) //nolint:gosec // a positive length
	if err := spendUpload(ctx, h.rl, h.rlCfg, int64(total+envelopeRoom)); err != nil {   //nolint:gosec // total is bounded by MaxUploadBytes (int64-safe)
		return nil, err
	}

	res, err := h.st.ReserveResponse(ctx, id, tok, files, envelopeRoom, store.UploadIdleTTL)
	if err != nil {
		return nil, failedRead(ctx, h.rl, h.rlCfg, err, ipKey, idKey)
	}
	// A refusal leaves the reservation to lapse on its own, within
	// store.UploadIdleTTL: the id is the caller's word until the store accepted
	// the token, so the hold cannot come first.
	if err := holdDeclared(ctx, h.rl, h.rlCfg, h.cfg.maxRecordBytes(), id, total+envelopeRoom); err != nil {
		return nil, holdError(err)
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
	if err := allowReadLimit(ctx, h.rl, ratelimit.ScopeKey(ratelimit.ScopeMeta, ratelimit.IPKey(ipFromCtx(ctx))), h.rlCfg.MetaPerMinute); err != nil {
		return nil, err
	}
	id, err := parseID(in.ID)
	if err != nil {
		return nil, storeError(err)
	}
	tok, err := tokenFromHeader(in.Authorization)
	if err != nil {
		return nil, storeError(err)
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
	ID            string `path:"id"`
	Authorization string `header:"Authorization" required:"false"`
	Body          struct {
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
	tok, err := tokenFromHeader(in.Authorization)
	if err != nil {
		return nil, storeError(err)
	}
	envelope, err := b64u(in.Body.Envelope)
	if err != nil {
		return nil, huma.Error400BadRequest("envelope must be base64url")
	}
	if err := validRequestEnvelope(envelope, MaxResponseEnvelopeBytes(h.cfg.MaxTextBytes, h.cfg.MaxFiles)); err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}

	ipKey, idKey := failedKeys(ctx, id, "respond")
	if err := checkClientFailed(ctx, h.rl, h.rlCfg, ipKey); err != nil {
		return nil, err
	}
	if err := h.st.CompleteResponse(ctx, id, tok, envelope); err != nil {
		return nil, failedRead(ctx, h.rl, h.rlCfg, err, ipKey, idKey)
	}
	releaseDeclared(ctx, h.rl, id)
	// A response with files is answered here, like a text-only PUT (§10).
	h.emit(ctx, audit.EventRequestAnswered, audit.OutcomeSuccess)
	return nil, nil
}

// MountRequestFileRoutes registers the raw response file routes on the chi
// router (§4.3). It must be called after RegisterRequests and after the /api
// middleware (WithClientIP) is installed, so the routes inherit no-store,
// request-id and the uniform 404. Uploads use the response upload
// token while the response is in progress; downloads use the grants a read
// returns.
func MountRequestFileRoutes(api chi.Router, st store.RequestStore, bs blob.Store, cfg RequestConfig, rl ratelimit.Limiter, rlCfg RateLimitConfig) {
	cfg.TransferTimeout = cmp.Or(cfg.TransferTimeout, defaultTransferTimeout)
	cfg.StallTimeout = cmp.Or(cfg.StallTimeout, defaultStallTimeout)
	h := &requestHandler{
		st:    st,
		bs:    bs,
		cfg:   cfg,
		rl:    rl,
		rlCfg: rlCfg,
	}
	api.Put("/requests/{id}/response/files/{file_id}", h.UploadResponseFile)
	api.Get("/requests/{id}/response/files/{file_id}", h.DownloadResponseFile)
}

// UploadResponseFile handles PUT
// /api/requests/{id}/response/files/{file_id}: one blob of the in-progress
// response, exact declared size, authorised by the response upload token
// (§4.3). The checks and the order are the secret upload route's.
func (h *requestHandler) UploadResponseFile(w http.ResponseWriter, req *http.Request) {
	uploads{
		label: "request", bs: h.bs, files: requestBlobs{h.st}, rl: h.rl, rlCfg: h.rlCfg,
		maxRecordBytes: h.cfg.maxRecordBytes(), transferTimeout: h.cfg.TransferTimeout, stallTimeout: h.cfg.StallTimeout,
	}.serve(w, req)
}

// DownloadResponseFile handles GET
// /api/requests/{id}/response/files/{file_id}: one response blob, authorised
// by a download grant from the read (§4.3). Range resumes follow the secret
// rules (§3.6).
func (h *requestHandler) DownloadResponseFile(w http.ResponseWriter, req *http.Request) {
	downloads{
		label: "request", bs: h.bs, checkGrant: h.st.RequestFileGrant, rl: h.rl, rlCfg: h.rlCfg,
		transferTimeout: h.cfg.TransferTimeout,
	}.serve(w, req)
}
