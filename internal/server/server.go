// Package server wires the HTTP layer: the chi router, the huma API under
// /api, health probes, security headers, request logging, Prometheus metrics
// and the embedded SPA.
package server

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/crstian19/sealbox/internal/audit"
	"github.com/crstian19/sealbox/internal/auth"
	"github.com/crstian19/sealbox/internal/blob"
	"github.com/crstian19/sealbox/internal/config"
	"github.com/crstian19/sealbox/internal/ratelimit"
	"github.com/crstian19/sealbox/internal/secret"
	"github.com/crstian19/sealbox/internal/store"
)

// Version is reported in the OpenAPI document. Release builds set it with
// -ldflags "-X github.com/crstian19/sealbox/internal/server.Version=...".
var Version = "dev"

// Handlers are the two HTTP surfaces: Public goes behind the ingress, Metrics
// is served on its own listener so /metrics is never exposed with the app.
type Handlers struct {
	Public  http.Handler
	Metrics http.Handler

	ready *atomic.Bool
}

// BeginShutdown makes /readyz answer 503, so the load balancer stops sending
// new requests during the drain window before the listeners close.
func (h Handlers) BeginShutdown() {
	h.ready.Store(false)
}

// Deps is the set of dependencies for server.New. Logger and SPA are mandatory;
// Store and SecretConfig are optional (nil means the secret endpoints are not
// registered). Ready is an optional probe run on every /readyz request; when
// nil, /readyz only checks the shutdown flag.
type Deps struct {
	Logger       *slog.Logger
	SPA          http.Handler
	Store        store.Store
	SecretConfig *secret.Config
	// RequestStore backs the request-a-secret endpoints (§4); nil disables
	// them. RequestConfig must be set too.
	RequestStore store.RequestStore
	// RequestConfig holds the request limits (§4.3, §9).
	RequestConfig *secret.RequestConfig
	// Brand holds the instance branding (always present, with defaults).
	Brand config.BrandConfig
	// Ready probes the backing store with a short timeout. A non-nil error
	// makes /readyz answer 503. Never called after BeginShutdown.
	Ready func(ctx context.Context) error
	// RateLimiter enforces spec §9. It is always set in production, in Valkey
	// when the store is in Valkey and in memory otherwise; nil turns
	// the limits off, which only tests do.
	RateLimiter     ratelimit.Limiter
	RateLimitConfig secret.RateLimitConfig
	// BlobStore is the blob store for file attachments; nil for tests.
	BlobStore blob.Store
	// Auth, when non-nil and with Mode != "off", registers /auth/login,
	// /auth/callback, /auth/logout and /api/v1/me, and guards secret creation
	// behind a valid session.
	Auth *auth.Auth
	// CreateAllowed, when not empty, limits secret and request creation to
	// clients inside those ranges (SEALBOX_CREATE_ALLOWED_CIDRS, §5). Reads,
	// responses, management and every other route stay open to everyone.
	CreateAllowed []netip.Prefix
	// PublicURL is the configured public URL of the instance
	// (SEALBOX_PUBLIC_URL). With Dev false and an https URL, every response
	// carries HSTS.
	PublicURL string
	// Dev disables the HSTS header, because the local instance may be served
	// over plain http.
	Dev bool
	// Auditor records the content-free audit events (§10). Nil records
	// nothing; the Prometheus counter still counts every event.
	Auditor audit.Auditor
}

// readyTimeout bounds the store probe in /readyz, so a slow or dead store
// cannot hold an HTTP request open.
const readyTimeout = 2 * time.Second

// New builds the handlers. dep is the collection of dependencies; logger is
// the slog logger, spa serves every path that no API or health route matches,
// so client-side routes such as /s/<id> reach the SPA.
func New(dep Deps) Handlers {
	return newHandlers(dep, nil)
}

// newHandlers lets tests mount extra routes (for example one that panics)
// behind the same middleware stack without shipping them. The branding gets
// its defaults here, so a zero Deps serves a plain sealbox.
func newHandlers(dep Deps, extra func(chi.Router)) Handlers {
	if dep.Brand.Name == "" {
		// A zero Deps serves the documented defaults, theme picker included.
		dep.Brand.Name = "sealbox"
		dep.Brand.ThemePicker = true
	}
	if dep.Brand.DefaultLang == "" {
		dep.Brand.DefaultLang = "en"
	}
	if dep.Brand.BrandPreset == "" {
		dep.Brand.BrandPreset = "terminal"
	}
	if dep.Brand.ThemeStyle == "" {
		dep.Brand.ThemeStyle = "neutral"
	}
	if dep.Brand.Intro == "" {
		dep.Brand.Intro = "short"
	}
	logger, spa, st, secCfg, readyFn := dep.Logger, dep.SPA, dep.Store, dep.SecretConfig, dep.Ready
	rl, rlCfg, bs, brand, authCfg := dep.RateLimiter, dep.RateLimitConfig, dep.BlobStore, dep.Brand, dep.Auth
	reqStore, reqCfg := dep.RequestStore, dep.RequestConfig
	m := newMetrics()
	// aud records the audit events: the counter first, then the sink the
	// operator configured.
	aud := m.auditor(dep.Auditor)
	ready := &atomic.Bool{}
	ready.Store(true)

	hsts := useHSTS(dep.PublicURL, dep.Dev)

	r := chi.NewRouter()
	r.Use(requestID)
	r.Use(observe(logger, m))
	r.Use(middleware.Recoverer)
	r.Use(securityHeaders(hsts))

	r.Get("/healthz", ok)
	r.Get("/readyz", func(w http.ResponseWriter, r *http.Request) {
		if !ready.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		if readyFn != nil {
			ctx, cancel := context.WithTimeout(r.Context(), readyTimeout)
			defer cancel()
			if err := readyFn(ctx); err != nil {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
		}
		ok(w, r)
	})

	// One set of auth handlers (and one OIDC provider) serves /auth and the
	// /api gate.
	var authHandlers *auth.Handlers
	if authCfg != nil && authCfg.Mode != "off" {
		authHandlers = auth.NewHandlers(authCfg, logger, aud)
	}

	r.Route("/api", func(api chi.Router) {
		// Unknown API paths get the same JSON 404 as an unknown id, never the
		// SPA shell: one encoder, byte-identical bodies (§5).
		api.NotFound(secret.NotFoundHandler)

		// API responses are never cached.
		api.Use(func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Cache-Control", "no-store")
				next.ServeHTTP(w, r)
			})
		})

		// Resolve the client IP once for the per-IP limits. The tokens come
		// from the Authorization header of each huma operation.
		api.Use(secret.WithClientIP(rlCfg.TrustedProxies))

		// The per-address limit of every call that names a secret or a request
		// (§9), before anything reads the id, the token or the body.
		api.Use(secret.LimitCalls(rl, rlCfg))

		// Creation network gate (§5): when SEALBOX_CREATE_ALLOWED_CIDRS is
		// set, only clients inside those ranges may create. It runs before the
		// login gate so an outside client is refused without a login, and it
		// shares the trusted-proxy rules of the rate limits.
		api.Use(auth.CreateNetworkGuard(dep.CreateAllowed, rlCfg.TrustedProxies))

		hc := huma.DefaultConfig("sealbox", Version)
		hc.OpenAPIPath = "/openapi"
		hc.DocsPath = ""
		hc.SchemasPath = ""
		// Drop the $schema link huma adds to every body: it echoes the Host header.
		hc.CreateHooks = nil
		// The router is mounted under /api, so the document must say so.
		hc.Servers = []*huma.Server{{URL: "/api"}}
		// Strip the `value` field from validation errors so the client never
		// sees back the raw request body (which may contain secret data).
		// The transformer runs on every response; only error bodies carry
		// ErrorDetail values, so success bodies pass through untouched.
		hc.Transformers = []huma.Transformer{func(_ huma.Context, _ string, v any) (any, error) {
			em, ok := v.(*huma.ErrorModel)
			if !ok {
				return v, nil
			}
			for _, d := range em.Errors {
				d.Value = nil
			}
			return em, nil
		}}

		// Auth: when on, guard secret creation behind a valid session and
		// serve /api/v1/me. The middleware must be registered before any
		// routes on this mux (chi requirement).
		if authHandlers != nil {
			api.Use(authHandlers.Middleware)
			api.Get("/v1/me", authHandlers.Me)
		}

		apiHuma := humachi.New(api, hc)

		if st != nil && secCfg != nil {
			// The handlers own their auditor: the copy keeps the caller's
			// config untouched.
			secCfgCopy := *secCfg
			secCfgCopy.Auditor = aud
			secret.Register(apiHuma, st, bs, secCfgCopy, rl, rlCfg)
			// File routes must be registered on the same router so they
			// inherit no-store, request-id and the 404 handler.
			// Deadline helpers are applied per-route via middleware.
			secret.MountFileRoutes(api, st, bs, secCfgCopy, rl, rlCfg)
		}
		if reqStore != nil && reqCfg != nil {
			reqCfgCopy := *reqCfg
			reqCfgCopy.Auditor = aud
			secret.RegisterRequests(apiHuma, reqStore, reqCfgCopy, rl, rlCfg)
			// Response file routes share the /api middleware stack, exactly
			// like the secret file routes.
			secret.MountRequestFileRoutes(api, reqStore, bs, reqCfgCopy, rl, rlCfg)
		}
	})

	// Auth routes: login, callback, logout (outside /api).
	if authHandlers != nil {
		r.Route("/auth", func(ar chi.Router) {
			ar.Get("/login", authHandlers.Login)
			ar.Get("/callback", authHandlers.Callback)
			ar.Post("/logout", authHandlers.Logout)
		})
	}

	// Brand routes: serve branding assets from in-memory content read at startup.
	r.Get("/branding.json", func(w http.ResponseWriter, r *http.Request) {
		serveBrandingJSON(w, r, brand)
	})
	r.Get("/brand/logo", func(w http.ResponseWriter, r *http.Request) {
		serveBrandImage(w, r, brand.Logo, brand.LogoType)
	})
	r.Get("/brand/favicon", func(w http.ResponseWriter, r *http.Request) {
		serveBrandImage(w, r, brand.Favicon, brand.FaviconType)
	})
	r.Get("/brand.css", func(w http.ResponseWriter, r *http.Request) {
		serveBrandCSS(w, r, brand.CSS)
	})
	// The tab and app icons stay on the instance default preset's kit: a
	// static icon cannot follow a per-browser preset choice. The header mark
	// is inline and does follow the painted theme.
	for path, route := range brandIconRoutes {
		r.Get(path, func(w http.ResponseWriter, r *http.Request) {
			serveBrandIcon(w, r, brand.BrandPreset, route)
		})
	}

	if extra != nil {
		extra(r)
	}
	r.NotFound(spa.ServeHTTP)
	return Handlers{Public: r, Metrics: m.handler(), ready: ready}
}

// NewHTTPServer wraps h in an http.Server with timeouts that bound slow
// clients. Large uploads (phase 2) will need per-route deadlines instead of
// the global WriteTimeout. The header limit follows spec §9: 16 KiB,
// so oversized request headers get a 431 instead of eating memory. Errors
// from the server go through the caller's slog logger, not stderr.
func NewHTTPServer(addr string, h http.Handler, logger *slog.Logger) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           h,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    16 << 10,
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelWarn),
	}
}

func ok(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write([]byte("ok"))
}

// useHSTS reports whether responses should carry Strict-Transport-Security:
// only when the instance knows its public URL is https and it is not in dev.
func useHSTS(publicURL string, dev bool) bool {
	if dev || publicURL == "" {
		return false
	}
	u, err := url.Parse(publicURL)
	return err == nil && u.Scheme == "https"
}

// securityHeaders sets the baseline of the security baseline on every response.
// API responses are never cached; Cache-Control is set
// per-route under /api instead. HSTS is set only on an https instance outside
// dev; includeSubDomains and preload are left out because the operator owns
// the other subdomains.
func securityHeaders(hsts bool) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			h := w.Header()
			if hsts {
				h.Set("Strict-Transport-Security", "max-age=31536000")
			}
			h.Set("Referrer-Policy", "no-referrer")
			h.Set("X-Content-Type-Options", "nosniff")
			h.Set("X-Frame-Options", "DENY")
			h.Set("Cross-Origin-Opener-Policy", "same-origin")
			h.Set("Cross-Origin-Resource-Policy", "same-origin")
			h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=(), usb=()")
			next.ServeHTTP(w, r)
		})
	}
}

// requestID gives every request a fresh random correlation id, stored where
// chi's middleware.GetReqID finds it and echoed in X-Request-Id. A client's
// own X-Request-Id is ignored: it would let anyone write text into our logs.
func requestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := rand.Text()
		w.Header().Set(middleware.RequestIDHeader, id)
		ctx := context.WithValue(r.Context(), middleware.RequestIDKey, id)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// observe wraps the response writer and records one log line and one metric
// set per request. It runs before Recoverer so a recovered panic still logs
// status 500 and records a 5xx. Route is the chi route pattern or "spa",
// never the raw path: paths carry secret ids from phase 1 on. request_id is
// the random correlation id from requestID, unrelated to any secret.
func observe(logger *slog.Logger, m *metrics) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ww := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
			start := time.Now()
			next.ServeHTTP(ww, r)

			route, method := routeLabel(r), methodLabel(r.Method)
			status := ww.Status()
			if status == 0 {
				status = http.StatusOK
			}
			m.requests.WithLabelValues(method, route, strconv.Itoa(status/100)+"xx", strconv.Itoa(status)).Inc()
			m.duration.WithLabelValues(method, route).Observe(time.Since(start).Seconds())

			logger.LogAttrs(r.Context(), slog.LevelInfo, "request",
				slog.String("request_id", middleware.GetReqID(r.Context())),
				slog.String("method", method),
				slog.String("route", route),
				slog.Int("status", status),
				slog.Duration("duration", time.Since(start)),
			)
		})
	}
}

// routeLabel returns the chi route pattern, or "spa" when nothing matched
// (the SPA fallback serves the request).
func routeLabel(r *http.Request) string {
	if rc := chi.RouteContext(r.Context()); rc != nil && rc.RoutePattern() != "" {
		return rc.RoutePattern()
	}
	return "spa"
}

// --- Brand handlers ---

// brandingJSON is the /branding.json response shape.
type brandingJSON struct {
	Name        string `json:"name"`
	DefaultLang string `json:"defaultLang"`
	HasLogo     bool   `json:"hasLogo"`
	HasFavicon  bool   `json:"hasFavicon"`
	// BrandPreset is the instance default sealbox preset: terminal, lacre or
	// ciruela. The UI uses it until a person chooses another one.
	BrandPreset string `json:"brandPreset"`
	// HasBrandCSS reports whether the operator mounted a brand stylesheet, so
	// the UI knows the stylesheet colour is the default seed instead of the
	// preset when nobody has chosen yet.
	HasBrandCSS bool `json:"hasBrandCSS"`
	// ThemePicker is false when the operator fixed the palette to the brand
	// seed: the UI then hides the header picker.
	ThemePicker bool `json:"themePicker"`
	// ThemeStyle is the instance default style: neutral or material.
	ThemeStyle string `json:"themeStyle"`
	// Intro is how much the create page explains below the form: full,
	// short or off.
	Intro       string `json:"intro"`
	FooterLinks []struct {
		Label string `json:"label"`
		URL   string `json:"url"`
	} `json:"footerLinks"`
}

// serveBrandingJSON serves /branding.json: the branding metadata the UI needs
// at startup (name, default language, whether a logo/favicon is set, footer links).
// Cache-Control: no-cache so a client revalidates on every load.
func serveBrandingJSON(w http.ResponseWriter, _ *http.Request, brand config.BrandConfig) {
	out := brandingJSON{
		Name:        brand.Name,
		DefaultLang: brand.DefaultLang,
		HasLogo:     len(brand.Logo) > 0,
		HasFavicon:  len(brand.Favicon) > 0,
		BrandPreset: brand.BrandPreset,
		HasBrandCSS: len(brand.CSS) > 0,
		ThemePicker: brand.ThemePicker,
		ThemeStyle:  brand.ThemeStyle,
		Intro:       brand.Intro,
	}
	for _, fl := range brand.FooterLinks {
		out.FooterLinks = append(out.FooterLinks, struct {
			Label string `json:"label"`
			URL   string `json:"url"`
		}{Label: fl.Label, URL: fl.URL})
	}
	body, err := json.Marshal(out)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write(body)
}

// serveBrandImage serves /brand/logo or /brand/favicon. When the content is
// empty, returns 404 (the UI falls back to the embedded sealbox mark).
// Content-Type comes from the stored type string; ETag is the content hash.
func serveBrandImage(w http.ResponseWriter, _ *http.Request, content []byte, contentType string) {
	if len(content) == 0 {
		http.NotFound(w, nil)
		return
	}
	hash := sha256.Sum256(content)
	etag := `"` + hex.EncodeToString(hash[:]) + `"`
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "public, max-age=86400")
	w.Header().Set("ETag", etag)
	setSVGHeaders(w, contentType)
	_, _ = w.Write(content)
}

// setSVGHeaders adds the sandbox CSP to an SVG response. SVG files can carry
// scripts; the CSP prevents one from running when the file is served from the
// app origin and navigated to directly.
func setSVGHeaders(w http.ResponseWriter, contentType string) {
	if contentType == "image/svg+xml" {
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'none'; sandbox")
	}
}

// serveBrandCSS serves /brand.css. When the CSS content is empty, returns
// 200 with an empty body (the UI links it unconditionally; an empty sheet
// is harmless and avoids a 404 in the console).
func serveBrandCSS(w http.ResponseWriter, _ *http.Request, content []byte) {
	w.Header().Set("Content-Type", "text/css; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=86400")
	if len(content) > 0 {
		hash := sha256.Sum256(content)
		w.Header().Set("ETag", `"`+hex.EncodeToString(hash[:])+`"`)
	}
	_, _ = w.Write(content)
}
