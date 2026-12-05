package server

import (
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5/middleware"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// metrics owns its registry, so two servers in one process (tests) never
// share counters and nothing leaks into the prometheus global registry.
type metrics struct {
	reg *prometheus.Registry

	// Dashboard: sum by (route) (rate(sealbox_http_requests_total[5m]))
	// Alert:     sum(rate(sealbox_http_requests_total{code="5xx"}[5m])) / sum(rate(sealbox_http_requests_total[5m])) > 0.01
	requests *prometheus.CounterVec

	// Dashboard: histogram_quantile(0.95, sum by (le, route) (rate(sealbox_http_request_duration_seconds_bucket[5m])))
	// Alert:     histogram_quantile(0.99, sum by (le) (rate(sealbox_http_request_duration_seconds_bucket{route!="spa"}[5m]))) > 1
	duration *prometheus.HistogramVec
}

func newMetrics() *metrics {
	m := &metrics{
		reg: prometheus.NewRegistry(),
		requests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "sealbox_http_requests_total",
			Help: "HTTP requests by method, route pattern and status class.",
		}, []string{"method", "route", "code"}),
		duration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "sealbox_http_request_duration_seconds",
			Help:    "HTTP request duration by method and route pattern.",
			Buckets: prometheus.DefBuckets,
		}, []string{"method", "route"}),
	}
	m.reg.MustRegister(
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
		m.requests,
		m.duration,
	)
	return m
}

// middleware records count and duration. route is the chi route pattern, or
// "spa" for the fallback: never the raw path, which carries secret ids. The
// status is bucketed into classes (2xx, 4xx…) to keep the label bounded.
func (m *metrics) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ww := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
		start := time.Now()
		next.ServeHTTP(ww, r)

		route, method := routeLabel(r), methodLabel(r.Method)
		m.requests.WithLabelValues(method, route, strconv.Itoa(ww.Status()/100)+"xx").Inc()
		m.duration.WithLabelValues(method, route).Observe(time.Since(start).Seconds())
	})
}

func (m *metrics) handler() http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET /metrics", promhttp.HandlerFor(m.reg, promhttp.HandlerOpts{}))
	return mux
}

// methodLabel keeps the method label bounded: clients can send any token.
func methodLabel(method string) string {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut,
		http.MethodPatch, http.MethodDelete, http.MethodOptions:
		return method
	default:
		return "other"
	}
}
