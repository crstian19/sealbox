// Package server wires the HTTP layer: the chi router, the huma API under
// /api, health probes, security headers, request logging, Prometheus metrics
// and the embedded SPA.
package server

import (
	"context"
	"crypto/rand"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/crstian19/sealbox/internal/config"
)

// Version is reported in the OpenAPI document. Release builds set it with
// -ldflags "-X github.com/crstian19/sealbox/internal/server.Version=...".
var Version = "dev"

// Handlers are the two HTTP surfaces: Public goes behind the ingress, Metrics
// is served on its own listener so /metrics is never exposed with the app.
type Handlers struct {
	Public  http.Handler
	Metrics http.Handler
}

// New builds the handlers. spa serves every path that no API or health route
// matches, so client-side routes such as /s/<id> reach the SPA.
func New(_ config.Config, logger *slog.Logger, spa http.Handler) Handlers {
	m := newMetrics()

	r := chi.NewRouter()
	r.Use(requestID)
	r.Use(middleware.Recoverer)
	r.Use(securityHeaders)
	r.Use(requestLogger(logger))
	r.Use(m.middleware)

	r.Get("/healthz", ok)
	r.Get("/readyz", ok)

	r.Route("/api", func(api chi.Router) {
		// Unknown API paths get a plain 404, never the SPA shell.
		api.NotFound(http.NotFound)

		hc := huma.DefaultConfig("sealbox", Version)
		hc.OpenAPIPath = "/openapi"
		hc.DocsPath = ""
		hc.SchemasPath = ""
		// Drop the $schema link huma adds to every body: it echoes the Host header.
		hc.CreateHooks = nil
		// The router is mounted under /api, so the document must say so.
		hc.Servers = []*huma.Server{{URL: "/api"}}
		registerAPI(humachi.New(api, hc))
	})

	r.NotFound(spa.ServeHTTP)
	return Handlers{Public: r, Metrics: m.handler()}
}

// NewHTTPServer wraps h in an http.Server with timeouts that bound slow
// clients. Large uploads (phase 2) will need per-route deadlines instead of
// the global WriteTimeout.
func NewHTTPServer(addr string, h http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           h,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    1 << 20,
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
// API responses are never cached.
func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		if r.URL.Path == "/api" || strings.HasPrefix(r.URL.Path, "/api/") {
			h.Set("Cache-Control", "no-store")
		}
		next.ServeHTTP(w, r)
	})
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

// requestLogger logs the matched route pattern, never the raw path: paths
// will carry secret ids from phase 1 on. request_id is the random
// correlation id from requestID, unrelated to any secret.
func requestLogger(logger *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ww := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
			start := time.Now()
			next.ServeHTTP(ww, r)

			logger.LogAttrs(r.Context(), slog.LevelInfo, "request",
				slog.String("request_id", middleware.GetReqID(r.Context())),
				slog.String("method", r.Method),
				slog.String("route", routeLabel(r)),
				slog.Int("status", ww.Status()),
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
