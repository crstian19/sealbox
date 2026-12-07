package server

import (
	"context"
	"net/http"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/crstian19/sealbox/internal/audit"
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

	// Dashboard: sum by (event, outcome) (rate(sealbox_audit_events_total[5m]))
	// Alert:     sum(rate(sealbox_audit_events_total{event="auth.denied"}[5m])) > 1
	//
	// The labels are the event type and the outcome only: an event never
	// carries an id, a token or a file name, and neither does a label (§10).
	auditEvents *prometheus.CounterVec
}

func newMetrics() *metrics {
	m := &metrics{
		reg: prometheus.NewRegistry(),
		requests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "sealbox_http_requests_total",
			Help: "HTTP requests by method, route pattern, status class and status code.",
		}, []string{"method", "route", "code", "status"}),
		duration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "sealbox_http_request_duration_seconds",
			Help:    "HTTP request duration by method and route pattern.",
			Buckets: prometheus.DefBuckets,
		}, []string{"method", "route"}),
		auditEvents: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "sealbox_audit_events_total",
			Help: "Audit events by event type and outcome.",
		}, []string{"event", "outcome"}),
	}
	m.reg.MustRegister(
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
		m.requests,
		m.duration,
		m.auditEvents,
	)
	return m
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

// countingAuditor records one metric per event before handing it to next, so a
// dashboard counts audit events even when the instance writes no log file
// (SEALBOX_AUDIT=off). The labels are the event type and the outcome only.
type countingAuditor struct {
	m    *metrics
	next audit.Auditor
}

// Audit counts e and then records it.
func (c countingAuditor) Audit(ctx context.Context, e audit.Event) {
	c.m.auditEvents.WithLabelValues(eventLabel(e.Name), outcomeLabel(e.Outcome)).Inc()
	c.next.Audit(ctx, e)
}

// auditor wraps next, or the no-op auditor when next is nil.
func (m *metrics) auditor(next audit.Auditor) audit.Auditor {
	if next == nil {
		next = audit.Nop{}
	}
	return countingAuditor{m: m, next: next}
}

// eventLabel keeps the event label bounded: only the known event types get a
// label of their own, anything else collapses to "other".
func eventLabel(name string) string {
	switch name {
	case audit.EventSecretCreated, audit.EventSecretRead, audit.EventSecretBurned,
		audit.EventRequestCreated, audit.EventRequestAnswered, audit.EventRequestRead,
		audit.EventAuthLogin, audit.EventAuthLogout, audit.EventAuthDenied:
		return name
	default:
		return "other"
	}
}

// outcomeLabel keeps the outcome label bounded.
func outcomeLabel(outcome string) string {
	switch outcome {
	case audit.OutcomeSuccess, audit.OutcomeFailure:
		return outcome
	default:
		return "other"
	}
}
