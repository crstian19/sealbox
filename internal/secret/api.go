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
	"log/slog"
	"math"
	"mime"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/go-chi/chi/v5"

	"github.com/crstian19/sealbox/internal/audit"
	"github.com/crstian19/sealbox/internal/blob"
	"github.com/crstian19/sealbox/internal/errtype"
	"github.com/crstian19/sealbox/internal/ratelimit"
	"github.com/crstian19/sealbox/internal/store"
	"github.com/crstian19/sealbox/internal/suite1"
)

// authHeader is the scheme of the Authorization header that carries every
// token and grant (§5): never in the URL, never in the body.
const authHeader = "Sealbox"

// requireJSONMediaType guards a create route whose body is optional: it
// answers 415 unless the request declares a JSON body (§5, §9). huma reads an
// absent body as "no body" whatever its media type, so without this guard an
// empty cross-site HTML form reserves a pending record with the defaults in a
// visitor's name: a form cannot set application/json, and a cross-origin
// request that does faces a preflight the server never allows. The web app and
// the CLI always send the header.
func requireJSONMediaType(api huma.API) huma.Middlewares {
	return huma.Middlewares{func(ctx huma.Context, next func(huma.Context)) {
		mediaType, _, err := mime.ParseMediaType(ctx.Header("Content-Type"))
		if err != nil || mediaType != "application/json" {
			_ = huma.WriteErr(api, ctx, http.StatusUnsupportedMediaType, "Content-Type must be application/json")
			return
		}
		next(ctx)
	}}
}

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
	// StallTimeout is how long an upload may wait for its next uploadStep bytes
	// (§9, 0 means the default of 30 seconds).
	StallTimeout time.Duration
	// Auditor records the content-free audit events of this surface (§10).
	// Nil means the events are dropped (audit.Nop).
	Auditor audit.Auditor
}

// RateLimitConfig holds the §9 limits each handler enforces.
type RateLimitConfig struct {
	CreatePerIP               int // reservations per IP per hour
	PendingPerIP              int // concurrent pending reservations per IP
	CallsPerMinute            int // calls that name a secret or a request, per IP per minute
	ReadPerMinute             int // reads per (token, IP) per minute
	FailedReadsPerMinute      int // failed reads per (id, IP) per minute
	FailedReadsPerIDPerMinute int // failed reads per id per minute (distributed-guesser ceiling)
	MetaPerMinute             int // meta and status calls per IP per minute
	// TrustedProxies may set X-Forwarded-For; empty means the TCP peer.
	TrustedProxies []netip.Prefix
	// RateLimitExempt lists the client networks that skip the per-IP
	// creation and read limits (SEALBOX_RATELIMIT_EXEMPT_CIDRS, §9). The
	// failed-attempt counters are never exempt.
	RateLimitExempt []netip.Prefix
	// UploadBytesPerIPPerHour is the per-client budget of declared padded
	// upload and envelope bytes per hour (SEALBOX_UPLOAD_BYTES_PER_IP_PER_HOUR, default
	// 1 GiB, 0 = off). A reservation whose declared padded bytes do not fit
	// is refused before anything is stored.
	UploadBytesPerIPPerHour int64
}

// Register adds every text-secret endpoint to api, backed by st. Call it
// after the huma API is built; the caller installs WithClientIP (server.New).
func Register(api huma.API, st store.Store, bs blob.Store, cfg Config, rl ratelimit.Limiter, rlCfg RateLimitConfig) {
	h := &handler{st: st, bs: bs, cfg: cfg, aud: orNop(cfg.Auditor), rl: rl, rlCfg: rlCfg}
	huma.Post(api, "/secrets", h.reserve, func(o *huma.Operation) {
		o.OperationID = "reserveSecret"
		o.Summary = "Reserve a secret record"
		o.MaxBodyBytes = smallBody
		o.Middlewares = append(requireJSONMediaType(api), guardBody(api, rl, rlCfg, false))
	})
	huma.Put(api, "/secrets/{id}", h.complete, func(o *huma.Operation) {
		o.OperationID = "completeSecret"
		o.Summary = "Complete a pending secret with the envelope"
		o.MaxBodyBytes = envelopeBody(MaxEnvelopeBytes(cfg.MaxTextBytes, cfg.MaxFiles))
		o.Middlewares = huma.Middlewares{guardBody(api, rl, rlCfg, true)}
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

// defaultTransferTimeout bounds one file transfer end to end (§9). The default
// 100 MiB file needs 175 KiB/s (1.4 Mbit/s) to make it.
const defaultTransferTimeout = 10 * time.Minute

// MountFileRoutes registers the raw file upload/download routes on the chi
// router. It must be called after Register and after the /api middleware
// (WithClientIP) is installed, so the routes inherit no-store, request-id and
// the uniform 404. The transfer deadlines follow §9.
func MountFileRoutes(api chi.Router, st store.Store, bs blob.Store, cfg Config, rl ratelimit.Limiter, rlCfg RateLimitConfig) {
	cfg.TransferTimeout = cmp.Or(cfg.TransferTimeout, defaultTransferTimeout)
	cfg.StallTimeout = cmp.Or(cfg.StallTimeout, defaultStallTimeout)
	h := &handler{st: st, bs: bs, cfg: cfg, aud: orNop(cfg.Auditor), rl: rl, rlCfg: rlCfg}
	api.Put("/secrets/{id}/files/{file_id}", h.Upload)
	api.Get("/secrets/{id}/files/{file_id}", h.Download)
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

// textEnvelopeOverhead is everything in a text envelope but the padded
// payload: version(1) + suite(1) + nonce(12) + tag(16).
const textEnvelopeOverhead = 30

// Payload bounds (§9). JSON writes a printable character, a newline or a tab in
// at most two bytes per byte of text, so twice the text limit holds any real
// text; only other control characters take six. A manifest entry is an id, a
// size, a type and a name, and the longest file name a common filesystem allows
// is 765 bytes.
const (
	payloadWrapperBytes  = 64
	manifestBytesPerFile = 1024
)

// envelopeLen returns the largest decoded envelope this instance accepts: the
// padded payload of a full text with a manifest of maxFiles files, plus
// overhead bytes around it.
func envelopeLen(maxTextBytes, maxFiles, overhead int) int {
	maxPayload := payloadWrapperBytes + 2*maxTextBytes + manifestBytesPerFile*maxFiles
	padded, err := suite1.PaddedLen(maxPayload)
	if err != nil {
		// PaddedLen fails only if maxPayload > maxPayloadLen (1 GiB).
		// That cannot happen because the config bounds both limits.
		// Fall back to a safe upper bound.
		return overhead + maxPayload + 256
	}
	return overhead + padded
}

// MaxEnvelopeBytes is the cap of one secret's envelope (§9), and what a
// reservation counts for it before the envelope exists.
func MaxEnvelopeBytes(maxTextBytes, maxFiles int) int {
	return envelopeLen(maxTextBytes, maxFiles, textEnvelopeOverhead)
}

// maxRecordBytes is the most one secret may declare: its files and the room for
// its envelope.
func (c Config) maxRecordBytes() int64 {
	return c.MaxUploadBytes + int64(MaxEnvelopeBytes(c.MaxTextBytes, c.MaxFiles))
}

// declaredFile is one file a create request declares, before it is validated
// (§3.1, §4.3, §9).
type declaredFile struct {
	FileID     string `json:"file_id"`
	PaddedSize int    `json:"padded_size"`
}

// validateDeclaredFiles checks the files a create request declares and turns
// them into store declarations (§3.1, §4.3, §9): the count, the id shape,
// duplicates, the padded size of each file and the total. An empty list is
// valid here; the request flow asks for at least one file before it calls.
// The total is returned because the secret flow reports it in its audit event.
func validateDeclaredFiles(in []declaredFile, maxFiles int, maxFileBytes, maxUploadBytes int64) ([]store.DeclaredFile, uint64, error) {
	if len(in) > maxFiles {
		return nil, 0, huma.Error400BadRequest(fmt.Sprintf("too many files: max %d", maxFiles))
	}
	// A declared padded size must be the suite1.BlobSize of some file length
	// within the limit, so any size in the range it spans is accepted. The
	// config bounds maxFileBytes below the length whose declared size stops
	// existing, so this cannot fail on a legal configuration: one that does is
	// a server fault, never a client error with zero as the upper bound.
	maxBlob, err := suite1.BlobSize(maxFileBytes)
	if err != nil {
		slog.Error("config: the file limit has no declared size", "error_type", errtype.Of(err))
		return nil, 0, huma.Error503ServiceUnavailable("Service Unavailable")
	}
	minBlob, _ := suite1.BlobSize(0)

	files := make([]store.DeclaredFile, len(in))
	seen := make(map[string]bool, len(in))
	var total uint64
	for i, f := range in {
		fid, err := b64u(f.FileID)
		if err != nil || len(fid) != store.IDSize {
			return nil, 0, huma.Error400BadRequest(fmt.Sprintf("file_id must be base64url of %d bytes", store.IDSize))
		}
		if seen[string(fid)] {
			return nil, 0, huma.Error400BadRequest("duplicate file id")
		}
		seen[string(fid)] = true
		if int64(f.PaddedSize) < minBlob || int64(f.PaddedSize) > maxBlob {
			return nil, 0, huma.Error400BadRequest(fmt.Sprintf("padded_size out of range: %d to %d", minBlob, maxBlob))
		}
		total += uint64(f.PaddedSize) //nolint:gosec // validated above
		files[i] = store.DeclaredFile{
			FileID:     fid,
			PaddedSize: uint64(f.PaddedSize), //nolint:gosec // validated above
		}
	}
	if total > uint64(maxUploadBytes) { //nolint:gosec // both are bounded by the config
		return nil, 0, huma.Error400BadRequest(fmt.Sprintf("total padded size exceeds %d bytes", maxUploadBytes))
	}
	return files, total, nil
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

// tokenFromHeader decodes the Authorization header value of a token route
// (§5). Every token input declares the field itself, with huma's
// `header:"Authorization" required:"false"` tag: huma does not look inside
// embedded structs for headers, and the header must never be required, because
// a missing one is the uniform 404 and not a validation error. A missing,
// malformed or wrong-length header is store.ErrNotFound, so the caller can
// never tell the failure apart from an unknown id.
func tokenFromHeader(value string) ([]byte, error) {
	if value == "" {
		return nil, store.ErrNotFound
	}
	return parseToken(value)
}

// tokenFromRequest decodes the Authorization header of a raw route, which
// writes its own response and so cannot use huma's header parameter.
func tokenFromRequest(r *http.Request) ([]byte, error) {
	return tokenFromHeader(r.Header.Get("Authorization"))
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
	// The global stored-bytes cap is a quota, not a fault: it answers the
	// uniform 429 every other limit answers, with the same body whether or not
	// an id exists (§9).
	if errors.Is(err, store.ErrStoredBytesFull) {
		return rateLimitError(storedBytesRetryAfter)
	}
	// Any other error: generic 503, logged once. Only the error's type is
	// logged: backend messages can quote keys, and keys carry secret ids.
	if fault, ok := errors.AsType[countFault](err); ok {
		err = fault.err
	}
	slog.Error("store: unexpected failure", "error_type", errtype.Of(err))
	return huma.Error503ServiceUnavailable("Service Unavailable")
}

// reserveBody is the optional JSON body of POST /api/secrets; a nil body
// means "use all defaults" (§5).
type reserveBody struct {
	Views            int            `json:"views,omitempty"`
	ExpirySeconds    int            `json:"expiry_seconds,omitempty"`
	MaxFailedAttempt int            `json:"max_failed_attempts,omitempty"`
	Files            []declaredFile `json:"files,omitempty"`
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

// storedBytesRetryAfter is the Retry-After of a reservation refused by the
// global stored-bytes cap (§9). The cap frees up when records burn or expire,
// which this request cannot know, so the answer names a conservative minute.
const storedBytesRetryAfter = time.Minute

// rateLimitError is the one 429 every limit returns, the same whether or
// not the secret exists (§9). Retry-After is rounded up, never 0.
func rateLimitError(retryAfter time.Duration) error {
	return huma.ErrorWithHeaders(
		huma.Error429TooManyRequests("Too Many Requests"),
		http.Header{"Retry-After": []string{retrySeconds(retryAfter)}},
	)
}

// retrySeconds renders a Retry-After value: whole seconds, rounded up, never 0.
func retrySeconds(d time.Duration) string {
	return strconv.Itoa(max(1, int((d+time.Second-1)/time.Second)))
}

// createQuota counts one creation against the per-IP limit and claims one of
// its concurrent pending slots (§9), unless the client network is exempt: an
// exempt network skips both, and the failed-attempt counters still bound it.
// The secret and the request flow create records the same way.
func createQuota(ctx context.Context, rl ratelimit.Limiter, rlCfg RateLimitConfig) error {
	if limitsExempt(ctx, rlCfg.RateLimitExempt) {
		return nil
	}
	if rl == nil {
		return nil
	}
	if err := allowAddress(ctx, rl, rl.Allow, ratelimit.ScopeCreate, rlCfg.CreatePerIP, time.Hour); err != nil {
		return err
	}
	if rlCfg.PendingPerIP <= 0 {
		return nil
	}
	key := ratelimit.ScopeKey(ratelimit.ScopePending, ratelimit.IPKey(ipFromCtx(ctx)))
	return limitResult(rl.Acquire(ctx, key, rlCfg.PendingPerIP, store.PendingTTL))
}

// releasePending frees the pending slot of a creation that completed or that
// was refused after createQuota (§9). A reservation completed from another
// address keeps its slot until the pending window ends, which only errs on the
// strict side. It runs on a detached context, so a client that leaves while its
// creation is refused does not keep the slot.
func releasePending(ctx context.Context, rl ratelimit.Limiter) {
	if rl == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), detachedLimiterTimeout)
	defer cancel()
	_ = rl.Release(ctx, ratelimit.ScopeKey(ratelimit.ScopePending, ratelimit.IPKey(ipFromCtx(ctx))))
}

// failedKeys returns the two failed-attempt counter keys of one id: the
// per-(id, client IP) key and the per-id key. The scope splits the counters by
// token kind, so a public link holder cannot fill the bucket the requester
// needs (§5 failed attempts).
func failedKeys(ctx context.Context, id []byte, scope string) (ipKey, idKey string) {
	ipKey = ratelimit.ScopeKey(ratelimit.ScopeFailed, ratelimit.IDKey(id), ratelimit.IPKey(ipFromCtx(ctx)), scope)
	idKey = ratelimit.ScopeKey(ratelimit.ScopeFailed, ratelimit.IDKey(id), scope)
	return ipKey, idKey
}

// checkClientFailed peeks the per-(id, IP) failed-attempt counter, so one
// client's flood of wrong tokens stops before touching the store (§9). The
// per-id ceiling is deliberately not peeked here: it bounds guesses, not
// readers, so it is applied after the store answered not found
// (failedCeiling). A client holding the right token therefore always reads,
// whatever the id-wide counter says. The 429 is the same whether or not the id
// exists, and the key is a hash, so it reveals nothing about the secret.
func checkClientFailed(ctx context.Context, rl ratelimit.Limiter, rlCfg RateLimitConfig, ipKey string) error {
	if rl == nil || rlCfg.FailedReadsPerMinute <= 0 {
		return nil
	}
	ok, retry, err := rl.Peek(ctx, ipKey, rlCfg.FailedReadsPerMinute, time.Minute)
	if err != nil {
		return storeError(err)
	}
	if !ok {
		return rateLimitError(retry)
	}
	return nil
}

// failedCeiling answers the uniform 429 when the per-id failed-attempt counter
// is full, so a distributed guesser cannot count past the ceiling (§9). It runs
// only after the store answered not found: the ceiling bounds guesses, never a
// reader, so the id being under attack does not lock the recipient out. The
// same 429 answers whether or not the id exists, so the counter reveals
// nothing about it.
func failedCeiling(ctx context.Context, rl ratelimit.Limiter, rlCfg RateLimitConfig, idKey string) error {
	if rl == nil || rlCfg.FailedReadsPerIDPerMinute <= 0 {
		return nil
	}
	ok, retry, err := rl.Peek(ctx, idKey, rlCfg.FailedReadsPerIDPerMinute, time.Minute)
	if err != nil {
		return storeError(err)
	}
	if !ok {
		return rateLimitError(retry)
	}
	return nil
}

// failedRead answers a store call that came back not found: it counts the
// failure on both counters and then answers the uniform 429 once the per-id
// ceiling is full, else the uniform 404 (§9). A store fault is not a guess and
// is mapped untouched. The count and the ceiling run on a context detached from
// the request with a short deadline, so a client that leaves right after its
// wrong guess still counts, and a limiter that cannot answer is the uniform 503
// rather than the 404 the guess was not counted for.
func failedRead(ctx context.Context, rl ratelimit.Limiter, rlCfg RateLimitConfig, cause error, ipKey, idKey string) error {
	if !errors.Is(cause, store.ErrNotFound) || rl == nil {
		return storeError(cause)
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), detachedLimiterTimeout)
	defer cancel()
	for _, key := range []string{ipKey, idKey} {
		if err := rl.Hit(ctx, key, time.Minute); err != nil {
			return storeError(countFault{err: err})
		}
	}
	if err := failedCeiling(ctx, rl, rlCfg, idKey); err != nil {
		return err
	}
	return storeError(cause)
}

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

// writeUniform429 is rateLimitError for the raw file routes: the same bytes and
// the same Retry-After.
func writeUniform429(w http.ResponseWriter, retryAfter time.Duration) {
	writeLimitError(w, rateLimitError(retryAfter))
}

// fileStoreTimeout bounds each store call of the raw file routes. The store
// client retries a lost connection until its context ends, so without a
// deadline an outage holds the connection instead of answering. Five seconds is
// far above a healthy round trip and still rides out a failover.
const fileStoreTimeout = 5 * time.Second

// writeFileStoreError answers a failed store call of a raw file route: the
// uniform 404 only when the store said not found, and the uniform 503 for any
// other failure, a timeout included. A recipient who already spent the
// view must never read an outage as "the file is gone". msg names the step; only
// the error's type is logged, because backend messages can quote keys.
func writeFileStoreError(w http.ResponseWriter, msg string, err error) {
	if errors.Is(err, store.ErrNotFound) {
		WriteNotFound(w)
		return
	}
	// A client that left is not a fault worth a log line.
	if !errors.Is(err, context.Canceled) {
		slog.Error(msg, "error_type", errtype.Of(err))
	}
	writeUniform503(w)
}

// allowReadLimit counts one request against a read-side bucket (reads, meta and
// status); nil when allowed, when the limiter is off or when the limit is
// disabled. The limiter still answers when the backend is at maxmemory, so a
// full store keeps serving existing records while creation keeps failing.
func allowReadLimit(ctx context.Context, rl ratelimit.Limiter, key string, limit int) error {
	if rl == nil || limit <= 0 {
		return nil
	}
	ok, retry, err := rl.AllowRead(ctx, key, limit, time.Minute)
	if err != nil {
		return storeError(err)
	}
	if !ok {
		return rateLimitError(retry)
	}
	return nil
}

// detachedLimiterTimeout bounds the limiter calls that must run even when the
// client is gone: the failed-read counters with the per-id ceiling peek that
// follows them, and the release of a pending slot. They run on a detached
// context, so this deadline is the server's, not the client's (§9).
const detachedLimiterTimeout = 2 * time.Second

// countFault is a failed-read counter, or a hold of declared bytes, that could
// not be written. It is a
// backend fault whatever its cause: the write runs on a detached context, so a
// deadline here means a slow limiter, not a client that left (storeError would
// otherwise answer "client gone"). storeError answers the uniform 503, the same
// body a down store gets, and only the not-found branch reaches it, so the 503
// still says nothing about whether the id exists.
type countFault struct{ err error }

func (f countFault) Error() string { return "failed-read counter: " + f.err.Error() }

func (h *handler) reserve(ctx context.Context, in *reserveInput) (*reserveOutput, error) {
	out := &reserveOutput{}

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

	files, total, err := validateDeclaredFiles(in.Body.Files, h.cfg.MaxFiles, h.cfg.MaxFileBytes, h.cfg.MaxUploadBytes)
	if err != nil {
		return nil, err
	}

	// Per-IP create limit and concurrent pending quota (§9), after the input is
	// known to be valid: an invalid request holds no slot.
	if err := createQuota(ctx, h.rl, h.rlCfg); err != nil {
		return nil, err
	}

	// Upload quota (§9): the declared padded bytes and the largest envelope
	// count against the client's hourly budget, checked here so an over-quota
	// reservation never reaches the store and never fails after the files are
	// uploaded. An exempt network skips it, like the other per-IP limits.
	envelopeRoom := uint64(MaxEnvelopeBytes(h.cfg.MaxTextBytes, h.cfg.MaxFiles))       //nolint:gosec // a positive length
	if err := spendUpload(ctx, h.rl, h.rlCfg, int64(total+envelopeRoom)); err != nil { //nolint:gosec // total is bounded by MaxUploadBytes (int64-safe)
		releasePending(ctx, h.rl)
		return nil, err
	}

	res, err := h.st.Reserve(ctx, store.Reservation{
		Views:             views,
		Expiry:            expiry,
		MaxFailedAttempts: mfa,
		Files:             files,
		EnvelopeBytes:     envelopeRoom,
	})
	if err != nil {
		releasePending(ctx, h.rl)
		return nil, storeError(err)
	}
	// The hold is named after the record, so it comes second and a refusal
	// takes the record back.
	if len(files) > 0 {
		if err := holdDeclared(ctx, h.rl, h.rlCfg, h.cfg.maxRecordBytes(), res.ID, total+envelopeRoom); err != nil {
			_ = h.st.Burn(ctx, res.ID, res.ManageToken)
			releasePending(ctx, h.rl)
			return nil, holdError(err)
		}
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
	ID            string `path:"id"`
	Authorization string `header:"Authorization" required:"false"`
	Body          struct {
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

	tok, err := tokenFromHeader(in.Authorization)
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
	// The reservation already counted this many bytes for the envelope.
	if len(envelope) > MaxEnvelopeBytes(h.cfg.MaxTextBytes, h.cfg.MaxFiles) {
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
	releasePending(ctx, h.rl)
	releaseDeclared(ctx, h.rl, id)
	return nil, nil
}

// metaInput is the path input of GET /api/secrets/{id}/meta.
type metaInput struct {
	ID            string `path:"id"`
	Authorization string `header:"Authorization" required:"false"`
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
	ID            string `path:"id"`
	Authorization string `header:"Authorization" required:"false"`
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
	tok, err := tokenFromHeader(in.Authorization)
	if err != nil {
		return nil, storeError(err)
	}

	// Per-(token, IP) read limit (§9), skipped for an exempt network. The
	// failed-read counters below still apply.
	if !limitsExempt(ctx, h.rlCfg.RateLimitExempt) {
		readKey := ratelimit.ScopeKey(ratelimit.ScopeRead, ratelimit.TokenKey(tok), ratelimit.IPKey(ipFromCtx(ctx)))
		if err := allowReadLimit(ctx, h.rl, readKey, h.rlCfg.ReadPerMinute); err != nil {
			return nil, err
		}
	}
	// The failed-attempt counters and the per-id ceiling guard this route
	// only, on purpose. The read token is the one token whose entropy an
	// attacker can grind down: with a password it is HKDF(K, password), so the
	// cap bounds online password guessing (§9, T4). The lookup, manage and
	// grant tokens on the sibling routes are full 32-byte random values, so
	// counting failures there would not raise the guessing bar (2^256) and
	// would instead give a party who knows only the id more surface to run the
	// per-id ceiling down and deny the recipient. So the gap is deliberate.
	failedIPKey, failedIDKey := failedKeys(ctx, id, "read")
	if err := checkClientFailed(ctx, h.rl, h.rlCfg, failedIPKey); err != nil {
		return nil, err
	}

	res, err := h.st.Read(ctx, id, tok)
	if err != nil {
		// §10: one event per read that reached the store, with the uniform
		// failure: the log never says whether the id, the token or the state
		// was wrong. A failed guess stopped before the store (malformed token,
		// rate limit) is only counted by the HTTP metrics.
		if errors.Is(err, store.ErrNotFound) {
			h.emit(ctx, audit.EventSecretRead, audit.OutcomeFailure, nil)
		}
		// A guess that could not be counted answers the backend 503, never the
		// 404 it was not counted for, and the per-id ceiling turns a
		// counted failure into the uniform 429 (failedRead).
		return nil, failedRead(ctx, h.rl, h.rlCfg, err, failedIPKey, failedIDKey)
	}
	h.emit(ctx, audit.EventSecretRead, audit.OutcomeSuccess, nil)

	out := &readOutput{}
	out.Body.Envelope = b64uEnc(res.Envelope)
	out.Body.Srv = b64uEnc(res.Srv)
	// The envelope grant lets the browser re-fetch the envelope for ten
	// minutes. A read that ran through the maxmemory fallback while views
	// remained does not write its envelope grant, so this token answers
	// the uniform 404 on GET /envelope; the record survives and the client can
	// read again. On the last view (and below maxmemory) the grant works.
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
	ID            string `path:"id"`
	Authorization string `header:"Authorization" required:"false"`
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

	tok, err := tokenFromHeader(in.Authorization)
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
	ID            string `path:"id"`
	Authorization string `header:"Authorization" required:"false"`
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
	ID            string `path:"id"`
	Authorization string `header:"Authorization" required:"false"`
}

func (h *handler) burn(ctx context.Context, in *burnInput) (*struct{}, error) {
	id, err := parseID(in.ID)
	if err != nil {
		return nil, storeError(err)
	}

	tok, err := tokenFromHeader(in.Authorization)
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

// Upload handles PUT /api/secrets/{id}/files/{file_id}, with the creator token
// of the pending secret.
func (h *handler) Upload(w http.ResponseWriter, req *http.Request) {
	uploads{
		label: "secret", bs: h.bs, files: secretBlobs{h.st}, rl: h.rl, rlCfg: h.rlCfg,
		maxRecordBytes: h.cfg.maxRecordBytes(), transferTimeout: h.cfg.TransferTimeout, stallTimeout: h.cfg.StallTimeout,
	}.serve(w, req)
}

// Download handles GET /api/secrets/{id}/files/{file_id}, with a download grant
// of a read.
func (h *handler) Download(w http.ResponseWriter, req *http.Request) {
	downloads{
		label: "secret", bs: h.bs, checkGrant: h.st.FileGrant, rl: h.rl, rlCfg: h.rlCfg,
		transferTimeout: h.cfg.TransferTimeout,
	}.serve(w, req)
}
