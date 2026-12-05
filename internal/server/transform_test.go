package server

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/crstian19/sealbox/internal/secret"
	"github.com/crstian19/sealbox/internal/store"
)

func TestErrorTransformerStripsValue(t *testing.T) {
	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, nil))
	h := New(Deps{
		Logger:       logger,
		SPA:          spaStub,
		Store:        store.NewMemory(storetestClock{}),
		SecretConfig: &secret.Config{MaxTextBytes: 65536, DefaultViews: 1, MaxViews: store.MaxViews, DefaultExpiry: 24 * time.Hour, MaxExpiry: store.MaxExpiry, MaxFailedAttempts: 0},
	})

	// Send a body that triggers validation: wrong type for views.
	rec := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/secrets", strings.NewReader(`{"views":"not-an-int"}`))
	req.Header.Set("Content-Type", "application/json")
	h.Public.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want %d; body: %s", rec.Code, http.StatusUnprocessableEntity, rec.Body.String())
	}

	// The body must not contain the echoed value.
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if _, ok := body["errors"]; !ok {
		t.Fatalf("no errors array in body: %s", rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "not-an-int") {
		t.Errorf("error body echoes request value: %s", rec.Body.String())
	}
}
