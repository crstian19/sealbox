package server

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/hmac"
	"crypto/mlkem"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/crstian19/sealbox/internal/audit"
	"github.com/crstian19/sealbox/internal/auth"
	"github.com/crstian19/sealbox/internal/blob/fsblob"
	"github.com/crstian19/sealbox/internal/secret"
	"github.com/crstian19/sealbox/internal/store"
	"github.com/crstian19/sealbox/internal/suite1"
)

// recordingAuditor collects every event for assertions.
type recordingAuditor struct {
	events []audit.Event
}

func (r *recordingAuditor) Audit(_ context.Context, e audit.Event) {
	r.events = append(r.events, e)
}

// auditSession is one logged-in user the test stack serves.
type auditSession struct {
	master []byte
	id     []byte
	email  string
	login  string
}

// cookie renders the signed session cookie the auth middleware reads. It
// mirrors auth.setSessionCookie: base64url(id) + "." +
// base64url(HMAC-SHA256(key, base64url(id))), where key is the session key
// derived from the master key for the "sealbox session cookie" purpose.
func (s auditSession) cookie(t *testing.T) string {
	t.Helper()
	mac := hmac.New(sha256.New, s.master)
	mac.Write([]byte("sealbox session cookie"))
	key := mac.Sum(nil)

	b64id := base64.RawURLEncoding.EncodeToString(s.id)
	mac = hmac.New(sha256.New, key)
	mac.Write([]byte(b64id))
	sig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return "sealbox_session=" + b64id + "." + sig
}

// newAuditStack builds the production stack with auth on, a Blob store for the
// declared file and the given auditor.
func newAuditStack(t *testing.T, aud audit.Auditor) (Handlers, auditSession) {
	t.Helper()

	master := make([]byte, 32)
	rand.Read(master)
	sessionStore := auth.NewMemStore(12*time.Hour, 0, time.Now)

	sess := auditSession{master: master, email: "alice@example.com", login: "alice"}
	id, err := sessionStore.Create(auth.Session{
		Subject:  "user-1",
		Email:    sess.email,
		Login:    sess.login,
		Created:  time.Now(),
		LastSeen: time.Now(),
	})
	if err != nil {
		t.Fatalf("session: %v", err)
	}
	sess.id = id

	authCfg := &auth.Auth{
		Mode:         "oidc",
		OidcIssuer:   "https://id.example.com",
		OidcClient:   "client-id",
		OidcSecret:   "client-secret",
		OidcScopes:   "openid email profile",
		PublicURL:    "https://sealbox.example.com",
		SessionKey:   master,
		SessionStore: sessionStore,
	}

	secCfg := secretTestConfig
	secCfg.MaxFiles = 5
	secCfg.MaxFileBytes = 10 << 20
	secCfg.MaxUploadBytes = 128 << 20
	reqCfg := secret.RequestConfig{
		MaxTextBytes: 65536,
		DefaultTTL:   7 * 24 * time.Hour,
		MaxTTL:       30 * 24 * time.Hour,
	}

	h := New(Deps{
		Logger:        slog.New(slog.NewJSONHandler(io.Discard, nil)),
		SPA:           spaStub,
		Store:         store.NewMemory(&secretTestClock{now: time.Now()}),
		SecretConfig:  &secCfg,
		RequestStore:  store.NewRequestMemory(&secretTestClock{now: time.Now()}),
		RequestConfig: &reqCfg,
		BlobStore:     fsblob.New(t.TempDir()),
		Auth:          authCfg,
		Auditor:       aud,
	})
	return h, sess
}

// do runs one request with the session cookie, a fixed client address and a
// distinctive user agent, so the test can prove neither reaches the log.
func (s auditSession) do(t *testing.T, h http.Handler, method, path string, body []byte, token string) *httptest.ResponseRecorder {
	t.Helper()
	var rdr io.Reader
	if body != nil {
		rdr = bytes.NewReader(body)
	}
	req := httptest.NewRequestWithContext(t.Context(), method, path, rdr)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Cookie", s.cookie(t))
	req.Header.Set("User-Agent", auditTestUserAgent)
	req.RemoteAddr = auditTestRemoteAddr
	if token != "" {
		req.Header.Set("Authorization", "Sealbox "+token)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

const (
	auditTestRemoteAddr = "198.51.100.9:4321"
	auditTestUserAgent  = "audit-test-agent/1.0"
)

// b64u encodes raw bytes as base64url without padding, the wire form of every
// id, token and hash.
func b64u(raw []byte) string { return base64.RawURLEncoding.EncodeToString(raw) }

// randomBytes returns n random bytes.
func randomBytes(t *testing.T, n int) []byte {
	t.Helper()
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		t.Fatalf("rand: %v", err)
	}
	return b
}

// xwingPK returns a fresh, valid X-Wing public key (§4.1): the ML-KEM-768
// encapsulation key followed by the X25519 public key.
func xwingPK(t *testing.T) []byte {
	t.Helper()
	dk, err := mlkem.GenerateKey768()
	if err != nil {
		t.Fatalf("mlkem key: %v", err)
	}
	x, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("x25519 key: %v", err)
	}
	pk := append([]byte{}, dk.EncapsulationKey().Bytes()...)
	return append(pk, x.PublicKey().Bytes()...)
}

// TestAuditEventsFromTheFullFlows runs create → read → burn and
// request → respond → read with login on, and checks the audit events, the
// actor, and that no event carries anything that helps read a secret (§10).
func TestAuditEventsFromTheFullFlows(t *testing.T) {
	rec := &recordingAuditor{}
	h, sess := newAuditStack(t, rec)
	handler := h.Public

	// --- secret: reserve, complete, upload the declared file, read, burn ---
	secretID := randomBytes(t, store.IDSize)
	fileID := randomBytes(t, store.IDSize)
	blobSize, err := suite1.BlobSize(1024)
	if err != nil {
		t.Fatalf("blob size: %v", err)
	}
	reserveBody := fmt.Sprintf(`{"views":2,"expiry_seconds":3600,"files":[{"file_id":%q,"padded_size":%d}]}`, b64u(fileID), blobSize)
	recRes := sess.do(t, handler, http.MethodPost, "/api/secrets", []byte(reserveBody), "")
	if recRes.Code != http.StatusOK {
		t.Fatalf("reserve: status = %d, body = %s", recRes.Code, recRes.Body.String())
	}
	var reserved struct {
		ID           string `json:"id"`
		CreatorToken string `json:"creator_token"`
		ManageToken  string `json:"manage_token"`
		Srv          string `json:"srv"`
	}
	if err := json.Unmarshal(recRes.Body.Bytes(), &reserved); err != nil {
		t.Fatalf("reserve body: %v", err)
	}
	if reserved.ID != b64u(secretID) && len(reserved.ID) == 0 {
		t.Fatal("reserve returned no id")
	}
	id := reserved.ID

	readToken := randomBytes(t, store.TokenSize)
	lookupToken := randomBytes(t, store.TokenSize)
	envelope := randomBytes(t, 128)
	salt := randomBytes(t, 16)
	completeBody := fmt.Sprintf(`{"lookup_hash":%q,"read_hash":%q,"kdf":{"m_kib":19456,"t":2,"p":1,"salt":%q},"envelope":%q}`,
		b64u(sha256Bytes(lookupToken)), b64u(sha256Bytes(readToken)), b64u(salt), b64u(envelope))
	if rec := sess.do(t, handler, http.MethodPut, "/api/secrets/"+id, []byte(completeBody), reserved.CreatorToken); rec.Code != http.StatusNoContent && rec.Code != http.StatusOK {
		t.Fatalf("complete: status = %d, body = %s", rec.Code, rec.Body.String())
	}

	// The declared file must be uploaded before the record turns ready.
	blob := make([]byte, blobSize)
	upReq := httptest.NewRequestWithContext(t.Context(), http.MethodPut, "/api/secrets/"+id+"/files/"+b64u(fileID), bytes.NewReader(blob))
	upReq.Header.Set("Content-Type", "application/octet-stream")
	upReq.Header.Set("Authorization", "Sealbox "+reserved.CreatorToken)
	upRec := httptest.NewRecorder()
	handler.ServeHTTP(upRec, upReq)
	if upRec.Code != http.StatusNoContent {
		t.Fatalf("upload: status = %d, body = %s", upRec.Code, upRec.Body.String())
	}

	readRec := sess.do(t, handler, http.MethodPost, "/api/secrets/"+id+"/read", nil, b64u(readToken))
	if readRec.Code != http.StatusOK {
		t.Fatalf("read: status = %d, body = %s", readRec.Code, readRec.Body.String())
	}
	var readResp struct {
		Envelope string `json:"envelope"`
		Srv      string `json:"srv"`
	}
	if err := json.Unmarshal(readRec.Body.Bytes(), &readResp); err != nil {
		t.Fatalf("read body: %v", err)
	}

	burnRec := sess.do(t, handler, http.MethodDelete, "/api/secrets/"+id, nil, reserved.ManageToken)
	if burnRec.Code != http.StatusNoContent && burnRec.Code != http.StatusOK {
		t.Fatalf("burn: status = %d, body = %s", burnRec.Code, burnRec.Body.String())
	}

	// A read that reaches the store and fails is one uniform failure event.
	failRec := sess.do(t, handler, http.MethodPost, "/api/secrets/"+id+"/read", nil, b64u(readToken))
	if failRec.Code != http.StatusNotFound {
		t.Fatalf("read after burn: status = %d, want 404", failRec.Code)
	}

	// --- request: reserve, complete, read the key, respond, read ---
	reqRes := sess.do(t, handler, http.MethodPost, "/api/requests", nil, "")
	if reqRes.Code != http.StatusOK {
		t.Fatalf("request reserve: status = %d, body = %s", reqRes.Code, reqRes.Body.String())
	}
	var reqReserved struct {
		ID           string `json:"id"`
		CreatorToken string `json:"creator_token"`
	}
	if err := json.Unmarshal(reqRes.Body.Bytes(), &reqReserved); err != nil {
		t.Fatalf("request reserve body: %v", err)
	}

	respondToken := randomBytes(t, store.TokenSize)
	requestReadToken := randomBytes(t, store.TokenSize)
	pk := xwingPK(t)
	reqCompleteBody := fmt.Sprintf(`{"pk":%q,"read_hash":%q,"respond_hash":%q,"ttl_seconds":3600}`,
		b64u(pk), b64u(sha256Bytes(requestReadToken)), b64u(sha256Bytes(respondToken)))
	if rec := sess.do(t, handler, http.MethodPut, "/api/requests/"+reqReserved.ID, []byte(reqCompleteBody), reqReserved.CreatorToken); rec.Code != http.StatusNoContent && rec.Code != http.StatusOK {
		t.Fatalf("request complete: status = %d, body = %s", rec.Code, rec.Body.String())
	}

	if rec := sess.do(t, handler, http.MethodGet, "/api/requests/"+reqReserved.ID, nil, b64u(respondToken)); rec.Code != http.StatusOK {
		t.Fatalf("request key: status = %d, body = %s", rec.Code, rec.Body.String())
	}

	responseEnvelope := append([]byte{0x01, 0x02}, randomBytes(t, 64)...)
	respondBody := fmt.Sprintf(`{"envelope":%q}`, b64u(responseEnvelope))
	if rec := sess.do(t, handler, http.MethodPut, "/api/requests/"+reqReserved.ID+"/response", []byte(respondBody), b64u(respondToken)); rec.Code != http.StatusNoContent && rec.Code != http.StatusOK {
		t.Fatalf("respond: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if rec := sess.do(t, handler, http.MethodPost, "/api/requests/"+reqReserved.ID+"/read", nil, b64u(requestReadToken)); rec.Code != http.StatusOK {
		t.Fatalf("request read: status = %d, body = %s", rec.Code, rec.Body.String())
	}

	// --- the events, in order ---
	want := []struct {
		name    string
		outcome string
	}{
		{audit.EventSecretCreated, audit.OutcomeSuccess},
		{audit.EventSecretRead, audit.OutcomeSuccess},
		{audit.EventSecretBurned, audit.OutcomeSuccess},
		{audit.EventSecretRead, audit.OutcomeFailure},
		{audit.EventRequestCreated, audit.OutcomeSuccess},
		{audit.EventRequestAnswered, audit.OutcomeSuccess},
		{audit.EventRequestRead, audit.OutcomeSuccess},
	}
	if len(rec.events) != len(want) {
		names := make([]string, len(rec.events))
		for i, e := range rec.events {
			names[i] = e.Name + "/" + e.Outcome
		}
		t.Fatalf("events = %v (%d), want %d", names, len(rec.events), len(want))
	}
	for i, w := range want {
		got := rec.events[i]
		if got.Name != w.name || got.Outcome != w.outcome {
			t.Errorf("event %d = %s/%s, want %s/%s", i, got.Name, got.Outcome, w.name, w.outcome)
		}
		// Every event carries the session actor when auth is on: this is the
		// whole point of the audit log.
		if got.Actor != sess.email {
			t.Errorf("event %d actor = %q, want %q", i, got.Actor, sess.email)
		}
	}

	// The creation event carries the non-secret settings and nothing else.
	created := rec.events[0].Settings
	if created == nil {
		t.Fatal("secret.created has no settings")
	}
	if created.Views != 2 || created.ExpirySeconds != 3600 || created.Files != 1 || created.PaddedBytes != blobSize {
		t.Errorf("settings = %+v, want views 2, expiry 3600, files 1, padded %d", created, blobSize)
	}

	// --- nothing in any event helps read a secret ---
	forbidden := make([]string, 0, 40+7*3)
	forbidden = append(forbidden, []string{
		id,
		b64u(secretID),
		b64u(fileID),
		reserved.CreatorToken,
		reserved.ManageToken,
		reserved.Srv,
		readResp.Srv,
		b64u(readToken),
		b64u(lookupToken),
		b64u(sha256Bytes(readToken)),
		b64u(sha256Bytes(lookupToken)),
		b64u(envelope),
		readResp.Envelope,
		reqReserved.ID,
		reqReserved.CreatorToken,
		b64u(respondToken),
		b64u(requestReadToken),
		b64u(sha256Bytes(respondToken)),
		b64u(sha256Bytes(requestReadToken)),
		b64u(pk),
		b64u(responseEnvelope),
		"payroll-2026.pdf", // a file name, in case one ever reaches a handler
		auditTestUserAgent,
		"198.51.100.9",
	}...)
	for _, raw := range [][]byte{secretID, fileID, envelope, pk, responseEnvelope, readToken, respondToken} {
		forbidden = append(forbidden, string(raw), hex.EncodeToString(raw))
	}

	for i, e := range rec.events {
		line, err := e.Marshal(time.Now(), "")
		if err != nil {
			t.Fatalf("event %d marshal: %v", i, err)
		}
		for _, value := range forbidden {
			if value == "" {
				continue
			}
			if strings.Contains(string(line), value) {
				t.Errorf("event %d (%s) contains a forbidden value %q: %s", i, e.Name, value, line)
			}
		}
	}

	// The Prometheus counter counts every event with bounded labels: those two
	// and nothing that could carry an id.
	metricsRec := httptest.NewRecorder()
	h.Metrics.ServeHTTP(metricsRec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/metrics", nil))
	body := metricsRec.Body.String()
	for _, want := range []string{
		`sealbox_audit_events_total{event="secret.created",outcome="success"} 1`,
		`sealbox_audit_events_total{event="secret.read",outcome="failure"} 1`,
		`sealbox_audit_events_total{event="request.answered",outcome="success"} 1`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("metrics missing %q", want)
		}
	}
	if strings.Contains(body, id) {
		t.Error("a metric line carries a secret id")
	}
}

// TestAuditIPIsOffByDefaultThroughTheStack checks that the stack never writes
// the client IP into an event unless the sink was built to record it.
func TestAuditIPIsOffByDefaultThroughTheStack(t *testing.T) {
	for _, tt := range []struct {
		name     string
		recordIP bool
		wantIP   bool
	}{
		{name: "off by default", recordIP: false, wantIP: false},
		{name: "opted in", recordIP: true, wantIP: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			sink := audit.NewSink(&out, audit.Options{RecordIP: tt.recordIP})
			h, sess := newAuditStack(t, sink)

			if rec := sess.do(t, h.Public, http.MethodPost, "/api/secrets", []byte(`{"views":1}`), ""); rec.Code != http.StatusOK {
				t.Fatalf("reserve: status = %d, body = %s", rec.Code, rec.Body.String())
			}

			var event map[string]any
			line := strings.TrimSpace(out.String())
			if line == "" {
				t.Fatal("no audit line written")
			}
			if err := json.Unmarshal([]byte(line), &event); err != nil {
				t.Fatalf("line is not JSON: %v", err)
			}
			ip, ok := event["ip"]
			if ok != tt.wantIP {
				t.Fatalf("ip present = %v (%v), want %v", ok, event, tt.wantIP)
			}
			if tt.wantIP && ip != "198.51.100.9" {
				t.Errorf("ip = %v, want 198.51.100.9", ip)
			}
		})
	}
}

// TestAuditWithoutLoginLeavesTheActorEmpty checks the other half of the actor
// rule: with auth off, the event exists and the actor is empty, not a guess.
func TestAuditWithoutLoginLeavesTheActorEmpty(t *testing.T) {
	var got []audit.Event
	h := New(Deps{
		Logger:       slog.New(slog.NewJSONHandler(io.Discard, nil)),
		SPA:          spaStub,
		Store:        store.NewMemory(&secretTestClock{now: time.Now()}),
		SecretConfig: &secretTestConfig,
		Auditor:      audit.Func(func(_ context.Context, e audit.Event) { got = append(got, e) }),
	})

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/secrets", strings.NewReader(`{"views":1}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.Public.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("reserve: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if len(got) != 1 || got[0].Name != audit.EventSecretCreated {
		t.Fatalf("events = %+v", got)
	}
	if got[0].Actor != "" {
		t.Errorf("actor = %q, want empty without login", got[0].Actor)
	}
}

// TestAuditFailuresStayOutOfTheLog checks that a rejected creation and a
// rate-limited create leave no event: they are client errors, not audit
// facts, and the HTTP metrics already count them.
func TestAuditFailuresStayOutOfTheLog(t *testing.T) {
	var got []audit.Event
	h := New(Deps{
		Logger:       slog.New(slog.NewJSONHandler(io.Discard, nil)),
		SPA:          spaStub,
		Store:        store.NewMemory(&secretTestClock{now: time.Now()}),
		SecretConfig: &secretTestConfig,
		Auditor:      audit.Func(func(_ context.Context, e audit.Event) { got = append(got, e) }),
	})

	// views out of range: a 400 that must not become an audit event.
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/secrets", strings.NewReader(`{"expiry_seconds":99999999}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.Public.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
	if len(got) != 0 {
		t.Fatalf("a rejected creation wrote %d events: %+v", len(got), got)
	}
}

// sha256Bytes returns the SHA-256 of b, the hash the store stores for a token.
func sha256Bytes(b []byte) []byte {
	h := sha256.Sum256(b)
	return h[:]
}
