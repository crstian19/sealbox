package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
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
		`sealbox_http_requests_total{code="2xx",method="GET",route="/healthz"} 1`,
		`sealbox_http_requests_total{code="2xx",method="GET",route="spa"} 1`,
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
