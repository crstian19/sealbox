// Package secret registers the text-secret HTTP endpoints (§5 of the protocol spec)
// on the huma API. Every failure the client can trigger returns the uniform
// 404: unknown id, wrong token, expired, burned and pending are
// byte-identical, so an id alone reveals nothing.
package secret

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/go-chi/chi/v5"

	"github.com/crstian19/sealbox/internal/audit"
	"github.com/crstian19/sealbox/internal/blob"
	"github.com/crstian19/sealbox/internal/ratelimit"
	"github.com/crstian19/sealbox/internal/store"
	"github.com/crstian19/sealbox/internal/suite1"
)

// authHeader is the scheme of the Authorization header that carries every
// token and grant (§5): never in the URL, never in the body.
const authHeader = "Sealbox"

// ctxKeyRequest is the context key under which the middleware stores the
// *http.Request so handlers can read the Authorization header.
type ctxKeyRequest struct{}

// Config holds the secret limits the endpoints enforce (§9).
type Config struct {
	// MaxTextBytes bounds the decoded envelope size (§9).
	MaxTextBytes int
	// DefaultViews is the default view count for a new secret (§9).
	DefaultViews int
	// MaxViews is the maximum view count (§9).
	MaxViews int
	// DefaultExpiry is the default lifetime (§9).
	DefaultExpiry time.Duration
	// MaxExpiry is the maximum lifetime (§9).
	MaxExpiry time.Duration
	// MaxFailedAttempts is the burn threshold for wrong read tokens (§9, 0 = off).
	MaxFailedAttempts int
	// MaxFileBytes bounds the plaintext size of one file (§9, default 100 MiB).
	MaxFileBytes int64
	// MaxUploadBytes bounds the total declared padded size per secret (§9,
	// default 128 MiB).
	MaxUploadBytes int64
	// MaxFiles bounds the declared file count (§9, default 10).
	MaxFiles int
	// TransferTimeout is the read+write deadline of one file transfer
	// (§9, 0 means the default of 10 minutes).
	TransferTimeout time.Duration
	// FirstByteTimeout is how long an upload may wait for its first byte
	// (§9, 0 means the default of 60 seconds).
	FirstByteTimeout time.Duration
	// Auditor records the content-free audit events of this surface (§10).
	// Nil means the events are dropped (audit.Nop).
	Auditor audit.Auditor
}

// RateLimitConfig holds the §9 limits each handler enforces.
type RateLimitConfig struct {
	CreatePerIP               int // reservations per IP per hour
	PendingPerIP              int // concurrent pending reservations per IP
	ReadPerMinute             int // reads per (token, IP) per minute
	FailedReadsPerMinute      int // failed reads per (id, IP) per minute
	FailedReadsPerIDPerMinute int // failed reads per id per minute (distributed-guesser ceiling)
	MetaPerMinute             int // meta and status calls per IP per minute
	PendingTTL                time.Duration
	// TrustedProxies may set X-Forwarded-For; empty means the TCP peer.
	TrustedProxies []netip.Prefix
	// RateLimitExempt lists the client networks that skip the per-IP
	// creation and read limits (SEALBOX_RATELIMIT_EXEMPT_CIDRS, §9). The
	// failed-attempt counters are never exempt.
	RateLimitExempt []netip.Prefix
	// UploadBytesPerIPPerHour is the per-client budget of declared padded
	// upload bytes per hour (SEALBOX_UPLOAD_BYTES_PER_IP_PER_HOUR, default
	// 1 GiB, 0 = off). A reservation whose declared padded bytes do not fit
	// is refused before anything is stored.
	UploadBytesPerIPPerHour int64
}

// Register adds every text-secret endpoint to api, backed by st. Call it
// after the huma API is built; the chi middleware that stores the request in
// the context is installed by the caller (server.New).
func Register(api huma.API, st store.Store, bs blob.Store, cfg Config, rl ratelimit.Limiter, rlCfg RateLimitConfig) {
	h := &handler{st: st, bs: bs, cfg: cfg, aud: orNop(cfg.Auditor), rl: rl, rlCfg: rlCfg}
	huma.Post(api, "/secrets", h.reserve, func(o *huma.Operation) {
		o.OperationID = "reserveSecret"
		o.Summary = "Reserve a secret record"
	})
	huma.Put(api, "/secrets/{id}", h.complete, func(o *huma.Operation) {
		o.OperationID = "completeSecret"
		o.Summary = "Complete a pending secret with the envelope"
	})
	huma.Get(api, "/secrets/{id}/meta", h.meta, func(o *huma.Operation) {
		o.OperationID = "secretMeta"
		o.Summary = "Read public metadata"
	})
	huma.Post(api, "/secrets/{id}/read", h.read, func(o *huma.Operation) {
		o.OperationID = "readSecret"
		o.Summary = "Read the secret (spends one view)"
	})
	huma.Get(api, "/secrets/{id}/envelope", h.envelope, func(o *huma.Operation) {
		o.OperationID = "secretEnvelope"
		o.Summary = "Re-fetch the envelope with an envelope grant"
	})
	huma.Get(api, "/secrets/{id}/status", h.status, func(o *huma.Operation) {
		o.OperationID = "secretStatus"
		o.Summary = "Read status with the manage token"
	})
	huma.Delete(api, "/secrets/{id}", h.burn, func(o *huma.Operation) {
		o.OperationID = "burnSecret"
		o.Summary = "Burn the secret"
	})
	huma.Get(api, "/limits", h.limits, func(o *huma.Operation) {
		o.OperationID = "limits"
		o.Summary = "Read the secret limits"
	})
	// File blob routes are mounted by the caller on the chi router
	// (MountFileRoutes) so they inherit the /api middleware stack.
}

// MountFileRoutes registers the raw file upload/download routes on the chi
// router. It must be called after Register and after the /api middleware
// (WithRequest, WithClientIP) is installed, so the routes inherit no-store,
// request-id and the uniform 404. The transfer deadlines follow §9:
// 10-minute read+write deadline per transfer, first upload byte within 60 s.
func MountFileRoutes(api chi.Router, st store.Store, bs blob.Store, cfg Config, rl ratelimit.Limiter, rlCfg RateLimitConfig) {
	h := &handler{
		st:               st,
		bs:               bs,
		cfg:              cfg,
		aud:              orNop(cfg.Auditor),
		rl:               rl,
		rlCfg:            rlCfg,
		TransferTimeout:  cmp.Or(cfg.TransferTimeout, 10*time.Minute),
		FirstByteTimeout: cmp.Or(cfg.FirstByteTimeout, 60*time.Second),
	}
	api.Put("/secrets/{id}/files/{file_id}", h.Upload)
	api.Get("/secrets/{id}/files/{file_id}", h.Download)
}

// WithRequest is a chi middleware that stores the *http.Request in the
// context under ctxKeyRequest so handlers can read the Authorization header.
// It must run before the huma router.
func WithRequest(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := context.WithValue(r.Context(), ctxKeyRequest{}, r)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// ctxKeyIP carries the client IP resolved by WithClientIP.
type ctxKeyIP struct{}

// WithClientIP resolves the client IP once per request (honouring only
// trusted proxies) for the per-IP limits. The IP is never logged.
func WithClientIP(trusted []netip.Prefix) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ip := ratelimit.ClientIP(r, trusted)
			ctx := context.WithValue(r.Context(), ctxKeyIP{}, ip)
			// The audit sink copies the IP into an event only when the
			// operator opted in (SEALBOX_AUDIT_IP).
			ctx = audit.WithClientIP(ctx, ip)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

func ipFromCtx(ctx context.Context) string {
	ip, _ := ctx.Value(ctxKeyIP{}).(string)
	return ip
}

// limitsExempt reports whether the client address skips the per-IP creation
// and read limits (SEALBOX_RATELIMIT_EXEMPT_CIDRS, §9): a reverse proxy's own
// address, or an internal subnet whose clients all share one NAT address. The
// failed-attempt counters and the meta limit are never exempt, so guessing
// and enumeration stay bounded for every client.
func limitsExempt(ctx context.Context, exempt []netip.Prefix) bool {
	return len(exempt) > 0 && ratelimit.Contains(exempt, ipFromCtx(ctx))
}

type handler struct {
	st    store.Store
	bs    blob.Store
	cfg   Config
	aud   audit.Auditor
	rl    ratelimit.Limiter
	rlCfg RateLimitConfig
	// Transfer deadlines for the file routes (§9). Overridable in tests so
	// a slow-transfer test runs in milliseconds.
	TransferTimeout  time.Duration // read+write deadline per file transfer
	FirstByteTimeout time.Duration // upload: first byte within this window
}

// orNop returns aud, or the no-op auditor when it is nil, so every call site
// records unconditionally.
func orNop(aud audit.Auditor) audit.Auditor {
	if aud == nil {
		return audit.Nop{}
	}
	return aud
}

// emit records one audit event (§10). It never carries an id, a token, a hash,
// an envelope or a file name: only what the event type asks for.
func (h *handler) emit(ctx context.Context, name, outcome string, settings *audit.Settings) {
	h.aud.Audit(ctx, audit.Event{
		Name:     name,
		Actor:    audit.ActorFromContext(ctx),
		Outcome:  outcome,
		Settings: settings,
	})
}

// maxEnvelopeLen computes the exact maximum decoded envelope length for a
// text secret whose text is at most maxTextBytes.
//
// The payload is {"kind":"text","text":"<text>"}, which JSON escapes to at
// most 6*maxTextBytes + 25 bytes (each text byte can become \uXXXX = 6 bytes;
// the wrapper {"kind":"text","text":""} is 25 bytes).
//
// The envelope is version(1) + suite(1) + nonce(12) + PaddedLen(payload) +
// tag(16) = 30 + PaddedLen(payload).
func maxEnvelopeLen(maxTextBytes int) int {
	// Worst-case JSON payload: 6*maxTextBytes + 25.
	maxPayload := 6*maxTextBytes + 25
	padded, err := suite1.PaddedLen(maxPayload)
	if err != nil {
		// PaddedLen fails only if maxPayload > maxPayloadLen (1 GiB).
		// That cannot happen because MaxTextBytes is bounded by config.
		// Fall back to a safe upper bound.
		return 30 + maxPayload + 256
	}
	return 30 + padded
}

// b64u decodes base64url without padding, rejecting non-canonical forms
// and any line breaks.
func b64u(s string) ([]byte, error) {
	if strings.ContainsAny(s, "\r\n") {
		return nil, errors.New("base64url: line break")
	}
	return base64.RawURLEncoding.Strict().DecodeString(s)
}

// b64uEnc encodes raw bytes as base64url without padding.
func b64uEnc(b []byte) string {
	return base64.RawURLEncoding.EncodeToString(b)
}

// parseID decodes a path id: b64u of 16 bytes, or store.ErrNotFound.
// A malformed id reveals nothing about the store (§5 uniform failures).
func parseID(s string) (store.ID, error) {
	id, err := b64u(s)
	if err != nil || len(id) != store.IDSize {
		return nil, store.ErrNotFound
	}
	return store.ID(id), nil
}

// parseToken decodes a raw token from the Authorization header value.
// The value must start with "Sealbox " followed by b64u of TokenSize bytes;
// anything else is store.ErrNotFound.
func parseToken(headerValue string) ([]byte, error) {
	// RFC 9110: the auth scheme is case-insensitive; compare it with EqualFold.
	prefix := authHeader + " "
	if len(headerValue) < len(prefix) || !strings.EqualFold(headerValue[:len(prefix)-1], authHeader) || headerValue[len(prefix)-1] != ' ' {
		return nil, store.ErrNotFound
	}
	v := headerValue[len(prefix):]
	tok, err := b64u(strings.TrimSpace(v))
	if err != nil || len(tok) != store.TokenSize {
		return nil, store.ErrNotFound
	}
	return tok, nil
}

// tokenFromRequest extracts the raw token from the Authorization header.
// It returns store.ErrNotFound for a missing, malformed or wrong-length
// header, so the caller can never tell the failure apart from an unknown id.
func tokenFromRequest(r *http.Request) ([]byte, error) {
	h := r.Header.Get("Authorization")
	if h == "" {
		return nil, store.ErrNotFound
	}
	return parseToken(h)
}

// storeError maps a store error to a huma status error. ErrInvalid becomes
// a 400; ErrNotFound becomes a uniform 404; context cancellation surfaces
// as client-gone; any other store failure returns a generic 503 with no
// detail, logged once at error level without id or token.
func storeError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, store.ErrInvalid) {
		return huma.Error400BadRequest(err.Error())
	}
	if errors.Is(err, store.ErrNotFound) {
		return huma.Error404NotFound("Not Found")
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		// Let client-gone surface; huma will handle it as a 4xx.
		return huma.Error400BadRequest("client gone")
	}
	// A full backend is expected under load: same 503, no log line.
	if errors.Is(err, store.ErrFull) {
		return huma.Error503ServiceUnavailable("Service Unavailable")
	}
	// Any other error: generic 503, logged once. Only the error's type is
	// logged: backend messages can quote keys, and keys carry secret ids.
	slog.Error("store: unexpected failure", "error_type", fmt.Sprintf("%T", err))
	return huma.Error503ServiceUnavailable("Service Unavailable")
}

// requestFromCtx retrieves the *http.Request stored by WithRequest.
func requestFromCtx(ctx context.Context) *http.Request {
	if v := ctx.Value(ctxKeyRequest{}); v != nil {
		return v.(*http.Request)
	}
	return nil
}

// reserveBody is the optional JSON body of POST /api/secrets; a nil body
// means "use all defaults" (§5).
type reserveBody struct {
	Views            int `json:"views,omitempty"`
	ExpirySeconds    int `json:"expiry_seconds,omitempty"`
	MaxFailedAttempt int `json:"max_failed_attempts,omitempty"`
	Files            []struct {
		FileID     string `json:"file_id"`
		PaddedSize int    `json:"padded_size"`
	} `json:"files,omitempty"`
}

// reserveInput is the JSON body of POST /api/secrets. The body is optional:
// a nil body means "use all defaults" (§5), so huma must not require it.
type reserveInput struct {
	Body *reserveBody
}

// reserveOutput is the JSON body of POST /api/secrets.
type reserveOutput struct {
	Body struct {
		ID           string `json:"id"`
		CreatorToken string `json:"creator_token"`
		ManageToken  string `json:"manage_token"`
		// Srv is the server key share the creator needs to derive file keys
		// at creation time (§3.3). Same trust level as read, which returns it.
		Srv    string `json:"srv"`
		Limits struct {
			MaxTextBytes      int   `json:"max_text_bytes"`
			DefaultViews      int   `json:"default_views"`
			MaxViews          int   `json:"max_views"`
			DefaultExpirySec  int   `json:"default_expiry_seconds"`
			MaxExpirySec      int   `json:"max_expiry_seconds"`
			MaxFailedAttempts int   `json:"max_failed_attempts"`
			MaxFileBytes      int64 `json:"max_file_bytes"`
			MaxUploadBytes    int64 `json:"max_upload_bytes"`
			MaxFiles          int   `json:"max_files"`
		} `json:"limits"`
	}
}

// rateLimitError is the one 429 every limit returns, the same whether or
// not the secret exists (§9). Retry-After is rounded up, never 0.
func rateLimitError(retryAfter time.Duration) error {
	secs := int((retryAfter + time.Second - 1) / time.Second)
	if secs < 1 {
		secs = 1
	}
	return huma.ErrorWithHeaders(
		huma.Error429TooManyRequests("Too Many Requests"),
		http.Header{"Retry-After": []string{strconv.Itoa(secs)}},
	)
}

// allow counts one request against a limit; nil when allowed or when rate

// writeProblem writes one failure body in the shape the huma error handler
// produces: the problem model in its own field order, ending with the newline
// json.Encoder adds. Every route, huma or raw, writes its failures through
// here, so a 404 from a JSON route and one from a raw file route are
// byte-identical (§5).
func writeProblem(w http.ResponseWriter, status int, detail string) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(&huma.ErrorModel{
		Title:  http.StatusText(status),
		Status: status,
		Detail: detail,
	})
}

// WriteNotFound writes the uniform 404 (§5): an unknown id, a wrong token and
// an expired secret answer the same status, headers and bytes.
func WriteNotFound(w http.ResponseWriter) {
	writeProblem(w, http.StatusNotFound, http.StatusText(http.StatusNotFound))
}

// NotFoundHandler writes the uniform 404 for an unknown path under /api, so
// the SPA shell never leaks into the API surface. It adapts WriteNotFound to
// the func(http.ResponseWriter, *http.Request) shape chi's NotFound takes.
func NotFoundHandler(w http.ResponseWriter, _ *http.Request) {
	WriteNotFound(w)
}

// writeUniform400 writes a uniform 400 JSON response for the raw file
// routes. The detail carries no id, token or envelope bytes.
func writeUniform400(w http.ResponseWriter, detail string) {
	writeProblem(w, http.StatusBadRequest, detail)
}

// writeUniform503 writes a uniform 503 JSON response for backend faults.
func writeUniform503(w http.ResponseWriter) {
	writeProblem(w, http.StatusServiceUnavailable, http.StatusText(http.StatusServiceUnavailable))
}

// allowLimit counts one request against a limit; nil when allowed, when the
// limiter is off or when the limit is disabled. A limiter fault is a backend
// fault (generic 503).
func allowLimit(ctx context.Context, rl ratelimit.Limiter, key string, limit int, window time.Duration) error {
	if rl == nil || limit <= 0 {
		return nil
	}
	ok, retry, err := rl.Allow(ctx, key, limit, window)
	if err != nil {
		return storeError(err)
	}
	if !ok {
		return rateLimitError(retry)
	}
	return nil
}

// spendBytes charges amount against the client's hourly byte budget (§9). It
// is the upload quota: the declared padded bytes of a reservation, checked
// before anything is stored, so an over-quota client gets the same 429 as
// every other limit and leaves no record behind. A limiter fault is a backend
// fault (generic 503).
func spendBytes(ctx context.Context, rl ratelimit.Limiter, key string, amount, limit int64, window time.Duration) error {
	if rl == nil || limit <= 0 {
		return nil
	}
	ok, retry, err := rl.Spend(ctx, key, amount, limit, window)
	if err != nil {
		return storeError(err)
	}
	if !ok {
		return rateLimitError(retry)
	}
	return nil
}

// countFailedReadTimeout bounds one failed-read counter write. The write runs
// on a detached context, so a client that leaves right after its wrong guess is
// still counted; this deadline is the server's, not the client's (§9).
const countFailedReadTimeout = 2 * time.Second

// countFault is a failed-read counter that could not be written. It is a
// backend fault whatever its cause: the write runs on a detached context, so a
// deadline here means a slow limiter, not a client that left (storeError would
// otherwise answer "client gone"). storeError answers the uniform 503, the same
// body a down store gets, and only the not-found branch reaches it, so the 503
// still says nothing about whether the id exists.
type countFault struct{ err error }

func (f countFault) Error() string { return "failed-read counter: " + f.err.Error() }

// countFailedRead counts one failed read on every key, and only for the uniform
// ErrNotFound: a store fault is not a guess. A counter that cannot be written
// fails the call rather than returning nil, because an uncounted guess would
// leave the limit open.
func countFailedRead(ctx context.Context, rl ratelimit.Limiter, cause error, keys ...string) error {
	if rl == nil || !errors.Is(cause, store.ErrNotFound) {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), countFailedReadTimeout)
	defer cancel()
	for _, key := range keys {
		if err := rl.Hit(ctx, key, time.Minute); err != nil {
			return countFault{err: err}
		}
	}
	return nil
}

// allow counts one secret request against a limit, using the shared helper.
func (h *handler) allow(ctx context.Context, key string, limit int, window time.Duration) error {
	return allowLimit(ctx, h.rl, key, limit, window)
}

func (h *handler) reserve(ctx context.Context, in *reserveInput) (*reserveOutput, error) {
	out := &reserveOutput{}

	// Per-IP create limit and concurrent pending quota (§9). An exempt network
	// skips both; the failed-read counters still bound it.
	if !limitsExempt(ctx, h.rlCfg.RateLimitExempt) {
		ip := ratelimit.IPKey(ipFromCtx(ctx))
		if err := h.allow(ctx, ratelimit.ScopeKey(ratelimit.ScopeCreate, ip), h.rlCfg.CreatePerIP, time.Hour); err != nil {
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

	// A nil body means "use all defaults".
	if in.Body == nil {
		in.Body = &reserveBody{}
	}

	views := in.Body.Views
	if views == 0 {
		views = h.cfg.DefaultViews
	}
	if views < 1 || views > h.cfg.MaxViews {
		return nil, huma.Error400BadRequest(fmt.Sprintf("views must be between 1 and %d", h.cfg.MaxViews))
	}

	// Validate expiry_seconds in seconds before multiplying, so huge
	// values are rejected instead of overflowing time.Duration.
	expiry := h.cfg.DefaultExpiry
	if in.Body.ExpirySeconds != 0 {
		if in.Body.ExpirySeconds < 1 || in.Body.ExpirySeconds > int(h.cfg.MaxExpiry.Seconds()) {
			return nil, huma.Error400BadRequest(fmt.Sprintf("expiry_seconds must be between 1 and %d", int(h.cfg.MaxExpiry.Seconds())))
		}
		expiry = time.Duration(in.Body.ExpirySeconds) * time.Second
	}

	mfa := in.Body.MaxFailedAttempt
	if mfa < 0 || mfa > h.cfg.MaxFailedAttempts {
		return nil, huma.Error400BadRequest(fmt.Sprintf("max_failed_attempts must be between 0 and %d", h.cfg.MaxFailedAttempts))
	}

	// Validate declared files (§3.1, §9): count, id shape, padded size.
	if len(in.Body.Files) > h.cfg.MaxFiles {
		return nil, huma.Error400BadRequest(fmt.Sprintf("too many files: max %d", h.cfg.MaxFiles))
	}

	files := make([]store.DeclaredFile, len(in.Body.Files))
	var total uint64
	seen := make(map[string]bool)
	for i, f := range in.Body.Files {
		fid, err := b64u(f.FileID)
		if err != nil || len(fid) != store.IDSize {
			return nil, huma.Error400BadRequest(fmt.Sprintf("file_id must be base64url of %d bytes", store.IDSize))
		}
		key := string(fid)
		if seen[key] {
			return nil, huma.Error400BadRequest("duplicate file id")
		}
		seen[key] = true

		// The declared padded size must equal suite1.BlobSize for some file
		// length <= maxFileBytes. Accept any value <= BlobSize(maxFileBytes).
		maxBlob, _ := suite1.BlobSize(h.cfg.MaxFileBytes)
		if f.PaddedSize < 0 || int64(f.PaddedSize) > maxBlob {
			return nil, huma.Error400BadRequest(fmt.Sprintf("padded_size out of range: max %d", maxBlob))
		}
		// The minimum padded size for a valid file is BlobSize(0) = 256 + 16 + 16 = 288.
		minBlob, _ := suite1.BlobSize(0)
		if int64(f.PaddedSize) < minBlob {
			return nil, huma.Error400BadRequest(fmt.Sprintf("padded_size too small: min %d", minBlob))
		}

		total += uint64(f.PaddedSize)
		files[i] = store.DeclaredFile{
			FileID:     fid,
			PaddedSize: uint64(f.PaddedSize), //nolint:gosec // validated above
		}
	}
	if total > uint64(h.cfg.MaxUploadBytes) { //nolint:gosec // maxUploadBytes is int64, total is uint64, both bounded by spec
		return nil, huma.Error400BadRequest(fmt.Sprintf("total padded size exceeds %d bytes", h.cfg.MaxUploadBytes))
	}

	// Upload quota (§9): the declared padded bytes count against the client's
	// hourly budget, checked here so an over-quota reservation never reaches
	// the store. An exempt network skips it, like the other per-IP limits.
	if !limitsExempt(ctx, h.rlCfg.RateLimitExempt) {
		key := ratelimit.ScopeKey(ratelimit.ScopeUpload, ratelimit.IPKey(ipFromCtx(ctx)))
		if err := spendBytes(ctx, h.rl, key, int64(total), h.rlCfg.UploadBytesPerIPPerHour, time.Hour); err != nil { //nolint:gosec // total is bounded by MaxUploadBytes (int64-safe)
			return nil, err
		}
	}

	res, err := h.st.Reserve(ctx, store.Reservation{
		Views:             views,
		Expiry:            expiry,
		MaxFailedAttempts: mfa,
		Files:             files,
	})
	if err != nil {
		return nil, storeError(err)
	}

	out.Body.ID = b64uEnc(res.ID)
	out.Body.CreatorToken = b64uEnc(res.CreatorToken)
	out.Body.ManageToken = b64uEnc(res.ManageToken)
	out.Body.Srv = b64uEnc(res.Srv)
	out.Body.Limits.MaxTextBytes = h.cfg.MaxTextBytes
	out.Body.Limits.DefaultViews = h.cfg.DefaultViews
	out.Body.Limits.MaxViews = h.cfg.MaxViews
	out.Body.Limits.DefaultExpirySec = int(h.cfg.DefaultExpiry.Seconds())
	out.Body.Limits.MaxExpirySec = int(h.cfg.MaxExpiry.Seconds())
	out.Body.Limits.MaxFailedAttempts = h.cfg.MaxFailedAttempts
	out.Body.Limits.MaxFileBytes = h.cfg.MaxFileBytes
	out.Body.Limits.MaxUploadBytes = h.cfg.MaxUploadBytes
	out.Body.Limits.MaxFiles = h.cfg.MaxFiles

	// §10: the creation event carries the non-secret settings the creator just
	// chose. It never carries the id, the tokens or any file id.
	h.emit(ctx, audit.EventSecretCreated, audit.OutcomeSuccess, &audit.Settings{
		Views:         views,
		ExpirySeconds: int64(expiry.Seconds()),
		Files:         len(files),
		PaddedBytes:   int64(total), //nolint:gosec // total is bounded by MaxUploadBytes (int64-safe)
	})
	return out, nil
}

// limitsInput is the (empty) input of GET /api/limits.
type limitsInput struct{}

// limitsOutput is the JSON body of GET /api/limits. It carries no secret
// data: only the §9 limits the client needs to validate before uploading.
type limitsOutput struct {
	Body struct {
		MaxTextBytes     int   `json:"max_text_bytes"`
		DefaultViews     int   `json:"default_views"`
		MaxViews         int   `json:"max_views"`
		DefaultExpirySec int   `json:"default_expiry_seconds"`
		MaxExpirySec     int   `json:"max_expiry_seconds"`
		MaxFileBytes     int64 `json:"max_file_bytes"`
		MaxUploadBytes   int64 `json:"max_upload_bytes"`
		MaxFiles         int   `json:"max_files"`
	}
}

// limits returns the §9 limits so the create page can validate attachments
// before it reserves. It creates no record and spends no quota.
func (h *handler) limits(_ context.Context, _ *limitsInput) (*limitsOutput, error) {
	out := &limitsOutput{}
	out.Body.MaxTextBytes = h.cfg.MaxTextBytes
	out.Body.DefaultViews = h.cfg.DefaultViews
	out.Body.MaxViews = h.cfg.MaxViews
	out.Body.DefaultExpirySec = int(h.cfg.DefaultExpiry.Seconds())
	out.Body.MaxExpirySec = int(h.cfg.MaxExpiry.Seconds())
	out.Body.MaxFileBytes = h.cfg.MaxFileBytes
	out.Body.MaxUploadBytes = h.cfg.MaxUploadBytes
	out.Body.MaxFiles = h.cfg.MaxFiles
	return out, nil
}

// completeInput is the JSON body of PUT /api/secrets/{id}.
type completeInput struct {
	ID   string `path:"id"`
	Body struct {
		LookupHash string    `json:"lookup_hash"`
		ReadHash   string    `json:"read_hash"`
		KDF        *kdfInput `json:"kdf,omitempty"`
		Envelope   string    `json:"envelope"`
	}
}

// kdfInput is the optional KDF parameters in a complete request.
type kdfInput struct {
	MKiB uint32 `json:"m_kib"`
	T    uint32 `json:"t"`
	P    uint32 `json:"p"`
	Salt string `json:"salt"`
}

func (h *handler) complete(ctx context.Context, in *completeInput) (*struct{}, error) {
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

	lookupHash, err := b64u(in.Body.LookupHash)
	if err != nil || len(lookupHash) != 32 {
		return nil, huma.Error400BadRequest("lookup_hash must be base64url of 32 bytes")
	}

	readHash, err := b64u(in.Body.ReadHash)
	if err != nil || len(readHash) != 32 {
		return nil, huma.Error400BadRequest("read_hash must be base64url of 32 bytes")
	}

	envelope, err := b64u(in.Body.Envelope)
	if err != nil {
		return nil, huma.Error400BadRequest("envelope must be base64url")
	}
	if len(envelope) == 0 {
		return nil, huma.Error400BadRequest("envelope must not be empty")
	}
	// Bound the decoded envelope exactly: the largest legal payload for
	// MaxTextBytes of text is {"kind":"text","text":"<text>"}, which JSON
	// escapes to at most 6*MaxTextBytes+25 bytes. The padded envelope is
	// version(1) + suite(1) + nonce(12) + PaddedLen(payload) + tag(16).
	// Rejecting anything larger is a client bug, not a store failure.
	maxEnvelope := maxEnvelopeLen(h.cfg.MaxTextBytes)
	if len(envelope) > maxEnvelope {
		return nil, huma.Error400BadRequest("envelope exceeds the maximum text size")
	}

	var kdf *store.KDFParams
	if in.Body.KDF != nil {
		salt, err := b64u(in.Body.KDF.Salt)
		if err != nil || len(salt) != 16 {
			return nil, huma.Error400BadRequest("kdf.salt must be base64url of 16 bytes")
		}
		kdf = &store.KDFParams{
			MemoryKiB: in.Body.KDF.MKiB,
			Time:      in.Body.KDF.T,
			Threads:   in.Body.KDF.P,
			Salt:      salt,
		}
	}

	err = h.st.Complete(ctx, id, tok, store.Completion{
		LookupHash: lookupHash,
		ReadHash:   readHash,
		KDF:        kdf,
		Envelope:   envelope,
	})
	if err != nil {
		return nil, storeError(err)
	}
	// The reservation is no longer pending: free its slot in the per-IP
	// quota. A reservation completed from another address keeps its slot
	// until the pending window ends, which only errs on the strict side.
	if h.rl != nil {
		_ = h.rl.Release(ctx, ratelimit.ScopeKey(ratelimit.ScopePending, ratelimit.IPKey(ipFromCtx(ctx))))
	}
	return nil, nil
}

// metaInput is the path input of GET /api/secrets/{id}/meta.
type metaInput struct {
	ID string `path:"id"`
}

// metaOutput is the JSON body of GET /api/secrets/{id}/meta.
type metaOutput struct {
	Body struct {
		KDF       *kdfOutput       `json:"kdf"`
		ExpiresAt string           `json:"expires_at"`
		ViewsLeft int              `json:"views_left"`
		Files     []metaFileOutput `json:"files"`
	}
}

// metaFileOutput is one file entry in a meta response. Only padded size is
// exposed so the client can pick a sink before spending a view.
type metaFileOutput struct {
	PaddedSize int64 `json:"padded_size"`
}

// kdfOutput is the KDF parameters in a meta response.
type kdfOutput struct {
	MKiB uint32 `json:"m_kib"`
	T    uint32 `json:"t"`
	P    uint32 `json:"p"`
	Salt string `json:"salt"`
}

func (h *handler) meta(ctx context.Context, in *metaInput) (*metaOutput, error) {
	// Per-IP meta/status limit (§9).
	if err := h.allow(ctx, ratelimit.ScopeKey(ratelimit.ScopeMeta, ratelimit.IPKey(ipFromCtx(ctx))), h.rlCfg.MetaPerMinute, time.Minute); err != nil {
		return nil, err
	}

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

	meta, err := h.st.Meta(ctx, id, tok)
	if err != nil {
		return nil, storeError(err)
	}

	out := &metaOutput{}
	if meta.KDF != nil {
		out.Body.KDF = &kdfOutput{
			MKiB: meta.KDF.MemoryKiB,
			T:    meta.KDF.Time,
			P:    meta.KDF.Threads,
			Salt: b64uEnc(meta.KDF.Salt),
		}
	}
	out.Body.ExpiresAt = meta.ExpiresAt.UTC().Format(time.RFC3339)
	out.Body.ViewsLeft = meta.ViewsLeft
	// Always an array (empty, never null) so the client can always iterate.
	out.Body.Files = make([]metaFileOutput, len(meta.Files))
	for i, f := range meta.Files {
		// Padded sizes stay far below the int64 range (the upload limit is
		// well under 2^63), but clamp explicitly to keep gosec quiet.
		size := f.PaddedSize
		if size > math.MaxInt64 {
			size = math.MaxInt64
		}
		out.Body.Files[i] = metaFileOutput{PaddedSize: int64(size)}
	}
	return out, nil
}

// readInput is the path input of POST /api/secrets/{id}/read.
type readInput struct {
	ID string `path:"id"`
}

// readOutput is the JSON body of POST /api/secrets/{id}/read.
type readOutput struct {
	Body struct {
		Envelope      string        `json:"envelope"`
		Srv           string        `json:"srv"`
		EnvelopeGrant *grantOutput  `json:"envelope_grant"`
		ViewsLeft     int           `json:"views_left"`
		FileGrants    []grantOutput `json:"file_grants"`
	}
}

// grantOutput is one grant in a response. FileID is set only for file
// grants; it is the declared file id (b64u), never a token or secret.
type grantOutput struct {
	Token     string `json:"token"`
	ExpiresAt string `json:"expires_at"`
	FileID    string `json:"file_id,omitempty"`
}

func (h *handler) read(ctx context.Context, in *readInput) (*readOutput, error) {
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

	// Per-(token, IP) read limit (§9), skipped for an exempt network. The
	// failed-read counters below still apply.
	if !limitsExempt(ctx, h.rlCfg.RateLimitExempt) {
		readKey := ratelimit.ScopeKey(ratelimit.ScopeRead, ratelimit.TokenKey(tok), ratelimit.IPKey(ipFromCtx(ctx)))
		if err := h.allow(ctx, readKey, h.rlCfg.ReadPerMinute, time.Minute); err != nil {
			return nil, err
		}
	}

	// Failed reads (§5, §9): two counters, both checked before the store and
	// counted only when the read fails. The per-(id, IP) counter uses the
	// FailedReadsPerMinute limit so one client's wrong guesses only block that
	// client; the per-id counter uses a higher ceiling so a distributed guesser
	// is still bounded without letting a single attacker lock the recipient
	// out. Both keys use hashes, never raw ids or IPs, so a 429 reveals
	// nothing about whether the secret exists.
	failedIPKey := ratelimit.ScopeKey(ratelimit.ScopeFailed, ratelimit.IDKey(id), ratelimit.IPKey(ipFromCtx(ctx)))
	failedIDKey := ratelimit.ScopeKey(ratelimit.ScopeFailed, ratelimit.IDKey(id))
	if h.rl != nil {
		if h.rlCfg.FailedReadsPerMinute > 0 {
			ok, retry, err := h.rl.Peek(ctx, failedIPKey, h.rlCfg.FailedReadsPerMinute, time.Minute)
			if err != nil {
				return nil, storeError(err)
			}
			if !ok {
				return nil, rateLimitError(retry)
			}
		}
		if h.rlCfg.FailedReadsPerIDPerMinute > 0 {
			ok, retry, err := h.rl.Peek(ctx, failedIDKey, h.rlCfg.FailedReadsPerIDPerMinute, time.Minute)
			if err != nil {
				return nil, storeError(err)
			}
			if !ok {
				return nil, rateLimitError(retry)
			}
		}
	}

	res, err := h.st.Read(ctx, id, tok)
	if err != nil {
		countErr := countFailedRead(ctx, h.rl, err, failedIPKey, failedIDKey)
		// §10: one event per read that reached the store, with the uniform
		// failure: the log never says whether the id, the token or the state
		// was wrong. A failed guess stopped before the store (malformed token,
		// rate limit) is only counted by the HTTP metrics.
		if errors.Is(err, store.ErrNotFound) {
			h.emit(ctx, audit.EventSecretRead, audit.OutcomeFailure, nil)
		}
		// A guess that could not be counted answers the backend 503, never the
		// 404 it was not counted for.
		if countErr != nil {
			return nil, storeError(countErr)
		}
		return nil, storeError(err)
	}
	h.emit(ctx, audit.EventSecretRead, audit.OutcomeSuccess, nil)

	out := &readOutput{}
	out.Body.Envelope = b64uEnc(res.Envelope)
	out.Body.Srv = b64uEnc(res.Srv)
	out.Body.EnvelopeGrant = &grantOutput{
		Token:     b64uEnc(res.EnvelopeGrant.Token),
		ExpiresAt: res.EnvelopeGrant.ExpiresAt.UTC().Format(time.RFC3339),
	}
	out.Body.ViewsLeft = res.ViewsLeft
	for _, fg := range res.FileGrants {
		out.Body.FileGrants = append(out.Body.FileGrants, grantOutput{
			Token:     b64uEnc(fg.Grant.Token),
			ExpiresAt: fg.Grant.ExpiresAt.UTC().Format(time.RFC3339),
			FileID:    b64uEnc(fg.FileID),
		})
	}
	return out, nil
}

// envelopeInput is the path input of GET /api/secrets/{id}/envelope.
type envelopeInput struct {
	ID string `path:"id"`
}

// envelopeOutput is the JSON body of GET /api/secrets/{id}/envelope.
type envelopeOutput struct {
	Body struct {
		Envelope string `json:"envelope"`
		Srv      string `json:"srv"`
	}
}

func (h *handler) envelope(ctx context.Context, in *envelopeInput) (*envelopeOutput, error) {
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

	res, err := h.st.Envelope(ctx, id, tok)
	if err != nil {
		return nil, storeError(err)
	}

	out := &envelopeOutput{}
	out.Body.Envelope = b64uEnc(res.Envelope)
	out.Body.Srv = b64uEnc(res.Srv)
	return out, nil
}

// statusInput is the path input of GET /api/secrets/{id}/status.
type statusInput struct {
	ID string `path:"id"`
}

// statusOutput is the JSON body of GET /api/secrets/{id}/status (§3.7 fields only).
type statusOutput struct {
	Body struct {
		State       string `json:"state"`
		ViewsLeft   int    `json:"views_left"`
		ViewsTotal  int    `json:"views_total"`
		CreatedAt   string `json:"created_at"`
		ExpiresAt   string `json:"expires_at"`
		FirstReadAt string `json:"first_read_at"`
		BurnedAt    string `json:"burned_at"`
	}
}

func (h *handler) status(ctx context.Context, in *statusInput) (*statusOutput, error) {
	// Per-IP meta/status limit (§9).
	if err := h.allow(ctx, ratelimit.ScopeKey(ratelimit.ScopeMeta, ratelimit.IPKey(ipFromCtx(ctx))), h.rlCfg.MetaPerMinute, time.Minute); err != nil {
		return nil, err
	}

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

	st, err := h.st.Status(ctx, id, tok)
	if err != nil {
		return nil, storeError(err)
	}

	out := &statusOutput{}
	out.Body.State = string(st.State)
	out.Body.ViewsLeft = st.ViewsLeft
	out.Body.ViewsTotal = st.ViewsTotal
	out.Body.CreatedAt = st.CreatedAt.UTC().Format(time.RFC3339)
	out.Body.ExpiresAt = st.ExpiresAt.UTC().Format(time.RFC3339)
	if !st.FirstReadAt.IsZero() {
		out.Body.FirstReadAt = st.FirstReadAt.UTC().Format(time.RFC3339)
	}
	if !st.BurnedAt.IsZero() {
		out.Body.BurnedAt = st.BurnedAt.UTC().Format(time.RFC3339)
	}
	return out, nil
}

// burnInput is the path input of DELETE /api/secrets/{id}.
type burnInput struct {
	ID string `path:"id"`
}

func (h *handler) burn(ctx context.Context, in *burnInput) (*struct{}, error) {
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

	if err := h.st.Burn(ctx, id, tok); err != nil {
		return nil, storeError(err)
	}
	// §10: a burn is a deliberate deletion; a failed burn is a wrong-token
	// guess and stays out of the audit log.
	h.emit(ctx, audit.EventSecretBurned, audit.OutcomeSuccess, nil)
	return nil, nil
}

// upload handles PUT /api/secrets/{id}/files/{file_id}. It is mounted on the
// chi router under /api and receives the security headers and request-middleware
// via the same stack. The response is raw (not huma) because we stream
// the blob body directly.
//
// Spec order (§3.1 steps 3-4):
//  1. DeclaredFilePaddedSize (checks pending + creator token + file id)
//  2. Content-Type: application/octet-stream and Content-Length == declared
//  3. blob.Put (stream the body)
//  4. store.MarkFileUploaded; if (4) fails, delete the blob
//
// Transfer deadlines (§9): 10-minute read+write deadline via
// http.ResponseController; first upload byte within 60 s.
func (h *handler) Upload(w http.ResponseWriter, req *http.Request) {
	ctx := req.Context()

	// Parse path ids.
	sid, err := parseID(req.PathValue("id"))
	if err != nil {
		WriteNotFound(w)
		return
	}
	fid, err := parseID(req.PathValue("file_id"))
	if err != nil {
		WriteNotFound(w)
		return
	}

	// Auth: creator token.
	tok, err := tokenFromRequest(req)
	if err != nil {
		WriteNotFound(w)
		return
	}

	// (1) DeclaredFilePaddedSize: checks pending, creator token and file id.
	declaredSize, err := h.st.DeclaredFilePaddedSize(ctx, sid, tok, fid)
	if err != nil {
		WriteNotFound(w)
		return
	}

	// (2) Content-Type must be application/octet-stream.
	if req.Header.Get("Content-Type") != "application/octet-stream" {
		writeUniform400(w, "unsupported media type")
		return
	}

	// Content-Length must match the declared size. A negative or missing
	// Content-Length is rejected: chunked uploads of an exact-size blob are
	// not supported (§9).
	if req.ContentLength != int64(declaredSize) { //nolint:gosec // declaredSize is bounded by MaxUploadBytes (int64-safe)
		writeUniform400(w, "content-length mismatch")
		return
	}

	// Key validation before reaching the blob store.
	key, err := blob.NewKey(sid, fid)
	if err != nil {
		WriteNotFound(w)
		return
	}

	// (4) Transfer deadlines (§9): 10-minute read+write deadline via
	// http.ResponseController; first upload byte within 60 s. Both durations
	// are hooks so tests run fast.
	rc := http.NewResponseController(w)
	var transferEnd time.Time
	if h.TransferTimeout > 0 {
		transferEnd = time.Now().Add(h.TransferTimeout)
		_ = rc.SetReadDeadline(transferEnd)
		_ = rc.SetWriteDeadline(transferEnd)
	}
	body := io.Reader(req.Body)
	if h.FirstByteTimeout > 0 {
		// The first byte must arrive soon; after it, the whole-transfer
		// deadline applies again. The short deadline must never outlive
		// the first read, or every upload over a minute would be cut.
		first := time.Now().Add(h.FirstByteTimeout)
		if transferEnd.IsZero() || first.Before(transferEnd) {
			_ = rc.SetReadDeadline(first)
			body = &firstByteReader{r: req.Body, onFirst: func() { _ = rc.SetReadDeadline(transferEnd) }}
		}
	}

	// (3) Stream to blob store. A size mismatch does NOT delete an earlier
	// good blob: Put is atomic per key and only writes on success, so the
	// previous value is untouched (fix(api) item 5).
	err = h.bs.Put(ctx, key.String(), body, int64(declaredSize)) //nolint:gosec // declaredSize is bounded by MaxUploadBytes (int64-safe)
	if err != nil {
		if errors.Is(err, blob.ErrSizeMismatch) {
			writeUniform400(w, "size does not match the declared size")
			return
		}
		if errors.Is(err, blob.ErrNotFound) || errors.Is(err, blob.ErrInvalid) {
			writeUniform400(w, "invalid blob input")
			return
		}
		// Backend fault: log once at error level with only the error type
		// (no ids, no tokens), then a uniform 503.
		slog.Error("secret: blob put failed", "error_type", fmt.Sprintf("%T", err))
		writeUniform503(w)
		return
	}

	// (4) Mark the file as uploaded. If this fails, delete the blob so a
	// ready record never points at a blob that was never committed.
	err = h.st.MarkFileUploaded(ctx, sid, tok, fid)
	if err != nil {
		_ = h.bs.Delete(ctx, key.String())
		WriteNotFound(w)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

// download handles GET /api/secrets/{id}/files/{file_id}.
func (h *handler) Download(w http.ResponseWriter, req *http.Request) {
	ctx := req.Context()

	sid, err := parseID(req.PathValue("id"))
	if err != nil {
		WriteNotFound(w)
		return
	}
	fid, err := parseID(req.PathValue("file_id"))
	if err != nil {
		WriteNotFound(w)
		return
	}

	// Auth: download grant in Authorization.
	grant, err := tokenFromRequest(req)
	if err != nil {
		WriteNotFound(w)
		return
	}

	// Verify the grant is valid for this file.
	err = h.st.FileGrant(ctx, sid, fid, grant)
	if err != nil {
		WriteNotFound(w)
		return
	}
	serveBlob(w, req, h.bs, h.TransferTimeout, sid, fid)
}

// serveBlob streams one blob to the client, honouring Range resumes (§3.6).
// The caller has already authenticated the request: the secret route checks a
// download grant, the request route a response file grant.
func serveBlob(w http.ResponseWriter, req *http.Request, bs blob.Store, transferTimeout time.Duration, sid, fid store.ID) {
	ctx := req.Context()

	// Key validation.
	key, err := blob.NewKey(sid, fid)
	if err != nil {
		WriteNotFound(w)
		return
	}

	// Check for Range header.
	rangeHdr := req.Header.Get("Range")
	if rangeHdr != "" {
		handleRange(w, req, bs, transferTimeout, key, rangeHdr)
		return
	}

	// No range: stream the whole file.
	r, size, err := bs.Get(ctx, key.String(), 0)
	if err != nil {
		if errors.Is(err, blob.ErrNotFound) {
			WriteNotFound(w)
			return
		}
		// Backend fault: log once at error level with only the error type.
		slog.Error("secret: blob get failed", "error_type", fmt.Sprintf("%T", err))
		writeUniform503(w)
		return
	}
	defer func() { _ = r.Close() }()

	// Transfer deadline (§9): 10-minute write deadline via ResponseController.
	rc := http.NewResponseController(w)
	if transferTimeout > 0 {
		_ = rc.SetWriteDeadline(time.Now().Add(transferTimeout))
	}

	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", "attachment; filename*=UTF-8''")
	w.Header().Set("Content-Length", fmt.Sprintf("%d", size))
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, r)
}

// handleRange serves a partial range request for a blob (§3.6). The Range
// must be a single open-ended range on a chunk boundary:
// "bytes=<start>-" where start-16 is divisible by ChunkSize+16. A start
// equal to the blob size returns 416 with "Content-Range: bytes */<size>"
// carrying the real size; a leading "+" is rejected; the meaningless
// maxBlob+16 bound is gone.
func handleRange(w http.ResponseWriter, req *http.Request, bs blob.Store, transferTimeout time.Duration, key blob.Key, rangeHdr string) {
	ctx := req.Context()

	// Parse Range: bytes=<start>-. Only open-ended single ranges are
	// supported (resume); "bytes=a-b" and multiple ranges are rejected.
	if !strings.HasPrefix(rangeHdr, "bytes=") {
		writeRange416(w, 0)
		return
	}
	rangeSpec := strings.TrimPrefix(rangeHdr, "bytes=")
	parts := strings.SplitN(rangeSpec, "-", 2)
	if len(parts) != 2 || parts[1] != "" {
		writeRange416(w, 0)
		return
	}

	startStr := parts[0]
	// Reject a leading "+": RFC 9110 allows it in a suffix range, but a
	// resume range never has one, so it is a client bug.
	if strings.HasPrefix(startStr, "+") {
		writeRange416(w, 0)
		return
	}
	start, err := strconv.ParseInt(startStr, 10, 64)
	if err != nil || start < 0 {
		writeRange416(w, 0)
		return
	}

	// Get the blob and the total size first: the 416 body must carry the
	// real size, and the boundary check compares against the chunk layout.
	r, totalSize, err := bs.Get(ctx, key.String(), 0)
	if err != nil {
		if errors.Is(err, blob.ErrNotFound) {
			WriteNotFound(w)
			return
		}
		slog.Error("secret: blob get failed", "error_type", fmt.Sprintf("%T", err))
		writeUniform503(w)
		return
	}
	defer func() { _ = r.Close() }()

	// Offset == size: 416 with the real size.
	if start == totalSize {
		writeRange416(w, totalSize)
		return
	}
	// Offset beyond the end: 416.
	if start > totalSize {
		writeRange416(w, totalSize)
		return
	}

	// Chunk boundary (§3.6): start must be 16 + k*(ChunkSize+16).
	if start < 16 {
		writeRange416(w, totalSize)
		return
	}
	offset := start - 16
	chunkSizeWithTag := suite1.ChunkSize + 16
	if offset%chunkSizeWithTag != 0 {
		writeRange416(w, totalSize)
		return
	}

	// Re-open at the requested offset for the actual range read.
	if err := r.Close(); err != nil {
		slog.Error("secret: blob close failed", "error_type", fmt.Sprintf("%T", err))
	}
	r, _, err = bs.Get(ctx, key.String(), start)
	if err != nil {
		if errors.Is(err, blob.ErrNotFound) {
			WriteNotFound(w)
			return
		}
		slog.Error("secret: blob get failed", "error_type", fmt.Sprintf("%T", err))
		writeUniform503(w)
		return
	}
	defer func() { _ = r.Close() }()

	// Transfer deadline (§9): 10-minute write deadline via ResponseController.
	rc := http.NewResponseController(w)
	if transferTimeout > 0 {
		_ = rc.SetWriteDeadline(time.Now().Add(transferTimeout))
	}

	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, totalSize-1, totalSize))
	w.Header().Set("Content-Length", fmt.Sprintf("%d", totalSize-start))
	w.Header().Set("Content-Disposition", "attachment; filename*=UTF-8''")
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusPartialContent)
	_, _ = io.Copy(w, r)
}

// writeRange416 writes a 416 response with the real blob size in the
// Content-Range header. size is 0 when the blob size is unknown.
func writeRange416(w http.ResponseWriter, size int64) {
	w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", size))
	w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
}

// firstByteReader calls onFirst once, after the first read that returns data.
type firstByteReader struct {
	r       io.Reader
	onFirst func()
	done    bool
}

func (f *firstByteReader) Read(p []byte) (int, error) {
	n, err := f.r.Read(p)
	if n > 0 && !f.done {
		f.done = true
		f.onFirst()
	}
	return n, err
}
