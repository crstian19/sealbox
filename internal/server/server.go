// Package server wires the HTTP layer: the chi router, the huma API under
// /api, health probes, security headers, request logging, Prometheus metrics
// and the embedded SPA.
package server

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"log/slog"
	"net/http"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/crstian19/sealbox/internal/auth"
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
	// Ready probes the backing store with a short timeout. A non-nil error
	// makes /readyz answer 503. Never called after BeginShutdown.
	Ready func(ctx context.Context) error
	// Auth, when non-nil and with Mode != "off", registers /auth/login,
	// /auth/callback, /auth/logout and /api/v1/me, and guards secret creation
	// behind a valid session.
	Auth *auth.Auth
}

// readyTimeout bounds the store probe in /readyz, so a slow or dead store
// cannot hold an HTTP request open.
const readyTimeout = 2 * time.Second

// New builds the handlers. dep is the collection of dependencies; logger is
// the slog logger, spa serves every path that no API or health route matches,
// so client-side routes such as /s/<id> reach the SPA.
func New(dep Deps) Handlers {
	return newHandlers(dep.Logger, dep.SPA, nil, dep.Store, dep.SecretConfig, dep.Ready, dep.Auth)
}

// newHandlers lets tests mount extra routes (for example one that panics)
// behind the same middleware stack without shipping them.
func newHandlers(logger *slog.Logger, spa http.Handler, extra func(chi.Router), st store.Store, secCfg *secret.Config, readyFn func(context.Context) error, authCfg *auth.Auth) Handlers {

	m := newMetrics()
	ready := &atomic.Bool{}
	ready.Store(true)

	r := chi.NewRouter()
	r.Use(requestID)
	r.Use(observe(logger, m))
	r.Use(middleware.Recoverer)
	r.Use(securityHeaders)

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

	r.Route("/api", func(api chi.Router) {
		// Unknown API paths get a JSON 404, never the SPA shell.
		api.NotFound(notFound)

		// API responses are never cached.
		api.Use(func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Cache-Control", "no-store")
				next.ServeHTTP(w, r)
			})
		})

		// Store the *http.Request in the context so secret handlers can read
		// the Authorization header.
		api.Use(secret.WithRequest)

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
		if authCfg != nil && authCfg.Mode != "off" {
			handlers := auth.NewHandlers(authCfg, logger)
			api.Use(handlers.Middleware)
			api.Get("/v1/me", handlers.Me)
		}

		apiHuma := humachi.New(api, hc)
		registerAPI(apiHuma)

		if st != nil && secCfg != nil {
			secret.Register(apiHuma, st, *secCfg)
		}
	})

	// Auth routes: login, callback, logout (outside /api).
	if authCfg != nil && authCfg.Mode != "off" {
		handlers := auth.NewHandlers(authCfg, logger)
		r.Route("/auth", func(ar chi.Router) {
			ar.Get("/login", handlers.Login)
			ar.Get("/callback", handlers.Callback)
			ar.Post("/logout", handlers.Logout)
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
// the global WriteTimeout. The header limit follows the protocol spec §9: 16 KiB,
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

type pingOutput struct {
	Body struct {
		Message string `json:"message" example:"pong"`
	}
}

func registerAPI(api huma.API) {
	huma.Get(api, "/ping", func(context.Context, *struct{}) (*pingOutput, error) {
		out := &pingOutput{}
		out.Body.Message = "pong"
		return out, nil
	})
}

func ok(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write([]byte("ok"))
}

// securityHeaders sets the baseline from the design notes on every response.
// API responses are never cached; Cache-Control is set
// per-route under /api instead.
func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=(), usb=()")
		next.ServeHTTP(w, r)
	})
}

// notFound returns a JSON 404 in the huma error shape for unknown /api
// paths, so the SPA shell never leaks into the API surface.
func notFound(w http.ResponseWriter, _ *http.Request) {
	body := &huma.ErrorModel{Status: http.StatusNotFound, Title: "Not Found", Detail: "Not Found"}
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(http.StatusNotFound)
	_ = json.NewEncoder(w).Encode(body)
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
			m.requests.WithLabelValues(method, route, strconv.Itoa(status/100)+"xx").Inc()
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
