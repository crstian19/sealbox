package server

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/crstian19/sealbox/internal/audit"
)

func TestMetrics(t *testing.T) {
	h, _ := newTestHandlers(t)

	get(t, h.Public, "/healthz")
	get(t, h.Public, "/s/c2VjcmV0LWlk")
	req := httptest.NewRequestWithContext(t.Context(), "PROPFIND", "/healthz", nil)
	h.Public.ServeHTTP(httptest.NewRecorder(), req)

	rec := get(t, h.Metrics, "/metrics")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /metrics status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{
		`sealbox_http_requests_total{code="2xx",method="GET",route="/healthz",status="200"} 1`,
		`sealbox_http_requests_total{code="2xx",method="GET",route="spa",status="200"} 1`,
		`method="other"`,
		`sealbox_http_request_duration_seconds_bucket`,
		`go_goroutines`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("metrics output lacks %q", want)
		}
	}
	for _, leak := range []string{"c2VjcmV0LWlk", "PROPFIND"} {
		if strings.Contains(body, leak) {
			t.Errorf("metrics output contains %q", leak)
		}
	}
}

func TestMetricsIncludeExactStatusCode(t *testing.T) {
	h := newHandlers(Deps{Logger: slog.Default(), SPA: spaStub}, func(r chi.Router) {
		r.Get("/limited", func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusTooManyRequests)
		})
	})

	get(t, h.Public, "/limited")
	body := get(t, h.Metrics, "/metrics").Body.String()
	want := `sealbox_http_requests_total{code="4xx",method="GET",route="/limited",status="429"} 1`
	if !strings.Contains(body, want) {
		t.Fatalf("metrics lack the exact 429 status:\n%s", body)
	}
}

func TestMetricsNotOnPublicHandler(t *testing.T) {
	h, _ := newTestHandlers(t)
	if body := get(t, h.Public, "/metrics").Body.String(); body != "spa" {
		t.Fatalf("public /metrics = %q, want the SPA fallback", body)
	}
}

func TestMetricsAreIsolatedPerServer(t *testing.T) {
	a, _ := newTestHandlers(t)
	b, _ := newTestHandlers(t)
	get(t, a.Public, "/healthz")
	if strings.Contains(get(t, b.Metrics, "/metrics").Body.String(), `route="/healthz"`) {
		t.Fatal("a request on one server shows up in another server's metrics")
	}
}

// TestAuditEventLabelsAreBounded checks the audit counter never takes a label
// from the event payload: a future event type collapses to "other" instead of
// widening the metric with something that could carry an id (§10).
func TestAuditEventLabelsAreBounded(t *testing.T) {
	m := newMetrics()
	rec := &recordingAuditor{}
	aud := m.auditor(rec)

	aud.Audit(t.Context(), audit.Event{Name: audit.EventSecretRead, Outcome: audit.OutcomeFailure})
	// An event type and an outcome that are not in the allowlist, carrying
	// something that looks like a secret id.
	aud.Audit(t.Context(), audit.Event{Name: "secret.c2VjcmV0LWlk", Outcome: "weird"})

	rec2 := httptest.NewRecorder()
	m.handler().ServeHTTP(rec2, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/metrics", nil))
	body := rec2.Body.String()

	for _, want := range []string{
		`sealbox_audit_events_total{event="secret.read",outcome="failure"} 1`,
		`sealbox_audit_events_total{event="other",outcome="other"} 1`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("metrics output lacks %q", want)
		}
	}
	if strings.Contains(body, "c2VjcmV0LWlk") {
		t.Error("a metric label carries a raw event value")
	}
	if len(rec.events) != 2 {
		t.Errorf("wrapped auditor recorded %d events, want 2", len(rec.events))
	}
}
