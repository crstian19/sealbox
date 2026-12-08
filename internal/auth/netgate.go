package auth

import (
	"encoding/json"
	"net/http"
	"net/netip"

	"github.com/crstian19/sealbox/internal/ratelimit"
)

// CreateNetworkGuard returns a middleware that refuses creation
// (SEALBOX_CREATE_ALLOWED_CIDRS, spec §5) from a client address outside
// allowed, with the 403 problem+json body below.
//
// It guards exactly the routes the login gate guards (isCreationRoute), so a
// recipient outside the allowed networks can still read, respond, manage,
// burn and fetch metadata. The client address comes from ratelimit.ClientIP,
// the same resolution the §9 rate limits use: X-Forwarded-For counts only
// when the TCP peer is one of trusted, so a spoofed header from an untrusted
// client cannot unlock creation.
//
// An empty allowed list means everyone may create, and the middleware is the
// identity function: an instance that does not ask for the restriction pays
// nothing. The ranges are never echoed to the client and never logged.
func CreateNetworkGuard(allowed, trusted []netip.Prefix) func(http.Handler) http.Handler {
	if len(allowed) == 0 {
		return func(next http.Handler) http.Handler { return next }
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !isCreationRoute(r) {
				next.ServeHTTP(w, r)
				return
			}
			if ratelimit.Contains(allowed, ratelimit.ClientIP(r, trusted)) {
				next.ServeHTTP(w, r)
				return
			}
			creationRestricted(w)
		})
	}
}

// creationRestricted writes the 403 problem+json response of a create request
// from an address outside SEALBOX_CREATE_ALLOWED_CIDRS. The body names no
// network and no address: it only says creation is restricted on this
// instance, which the UI shows as a clear message instead of a generic error.
func creationRestricted(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(http.StatusForbidden)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"type":   "about:blank",
		"title":  "Forbidden",
		"status": http.StatusForbidden,
		"detail": "creating secrets is restricted on this instance",
	})
}
