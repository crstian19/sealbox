package audit

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/crstian19/sealbox/internal/config"
)

// fixedTime is the clock every sink test uses, so the time field is exact.
var fixedTime = time.Date(2026, 2, 3, 4, 5, 6, 7000, time.UTC)

func fixedOptions() Options { return Options{Now: func() time.Time { return fixedTime }} }

// decodeLines splits a sink output into one map per JSON line.
func decodeLines(t *testing.T, out string) []map[string]any {
	t.Helper()
	var events []map[string]any
	sc := bufio.NewScanner(strings.NewReader(out))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var e map[string]any
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			t.Fatalf("line is not JSON: %v (%q)", err, line)
		}
		events = append(events, e)
	}
	if err := sc.Err(); err != nil {
		t.Fatalf("scan: %v", err)
	}
	return events
}

// TestSinkJSONShape pins the wire shape of an audit line (spec §10).
func TestSinkJSONShape(t *testing.T) {
	yes := true
	tests := []struct {
		name        string
		event       Event
		wantKeys    []string
		absentKeys  []string
		wantSetting map[string]any
	}{{
		name:       "a read carries no settings",
		event:      Event{Name: EventSecretRead, Actor: "alice@example.com", Outcome: OutcomeSuccess},
		wantKeys:   []string{"time", "log", "event", "actor", "outcome"},
		absentKeys: []string{"settings", "ip"},
	}, {
		name: "a creation carries the non-secret settings",
		event: Event{
			Name:    EventSecretCreated,
			Actor:   "alice@example.com",
			Outcome: OutcomeSuccess,
			Settings: &Settings{
				Views:         2,
				ExpirySeconds: 3600,
				HasPassword:   &yes,
				Files:         3,
				PaddedBytes:   4096,
			},
		},
		wantKeys: []string{"time", "log", "event", "actor", "outcome", "settings"},
		wantSetting: map[string]any{
			"views":          float64(2),
			"expiry_seconds": float64(3600),
			"has_password":   true,
			"files":          float64(3),
			"padded_bytes":   float64(4096),
		},
	}, {
		name: "an unknown password is omitted, not guessed",
		event: Event{
			Name:     EventSecretCreated,
			Outcome:  OutcomeSuccess,
			Settings: &Settings{Views: 1, ExpirySeconds: 60},
		},
		wantKeys: []string{"settings"},
		wantSetting: map[string]any{
			"views":          float64(1),
			"expiry_seconds": float64(60),
			"files":          float64(0),
			"padded_bytes":   float64(0),
		},
	}}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			NewSink(&buf, fixedOptions()).Audit(t.Context(), tt.event)

			events := decodeLines(t, buf.String())
			if len(events) != 1 {
				t.Fatalf("lines = %d, want 1", len(events))
			}
			got := events[0]
			for _, k := range tt.wantKeys {
				if _, ok := got[k]; !ok {
					t.Errorf("missing key %q in %v", k, got)
				}
			}
			for _, k := range tt.absentKeys {
				if _, ok := got[k]; ok {
					t.Errorf("unexpected key %q in %v", k, got)
				}
			}
			if got["log"] != "audit" {
				t.Errorf("log = %v, want audit", got["log"])
			}
			if got["time"] != fixedTime.Format(time.RFC3339Nano) {
				t.Errorf("time = %v, want %v", got["time"], fixedTime.Format(time.RFC3339Nano))
			}
			if got["event"] != tt.event.Name || got["outcome"] != tt.event.Outcome {
				t.Errorf("event/outcome = %v/%v", got["event"], got["outcome"])
			}
			if tt.wantSetting != nil {
				settings, ok := got["settings"].(map[string]any)
				if !ok {
					t.Fatalf("settings = %T, want an object", got["settings"])
				}
				for k, want := range tt.wantSetting {
					if settings[k] != want {
						t.Errorf("settings[%q] = %v, want %v", k, settings[k], want)
					}
				}
			}
		})
	}
}

// TestSinkFileMode checks the file mode: the sink creates the log with 0600 and
// appends one line per event.
func TestSinkFileMode(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.log")
	auditor, closeFn, err := Open(config.AuditConfig{Mode: "file", File: path}, nil)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if closeFn == nil {
		t.Fatal("file mode must return a close function")
	}
	auditor.Audit(t.Context(), Event{Name: EventRequestCreated, Outcome: OutcomeSuccess})
	auditor.Audit(t.Context(), Event{Name: EventRequestRead, Outcome: OutcomeSuccess})
	if err := closeFn(); err != nil {
		t.Fatalf("close: %v", err)
	}
	// A second call is a no-op, never a double close.
	if err := closeFn(); err != nil {
		t.Fatalf("second close: %v", err)
	}

	fi, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if perm := fi.Mode().Perm(); perm != 0o600 {
		t.Errorf("mode = %o, want 600", perm)
	}

	raw, err := os.ReadFile(path) //nolint:gosec // G304: the path is a t.TempDir() file the test created.
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	events := decodeLines(t, string(raw))
	if len(events) != 2 {
		t.Fatalf("lines = %d, want 2", len(events))
	}
	if events[0]["event"] != EventRequestCreated || events[1]["event"] != EventRequestRead {
		t.Errorf("events = %v, %v", events[0]["event"], events[1]["event"])
	}

	// A closed sink drops the event instead of writing after the operator
	// rotated the file.
	if buf, ok := auditor.(*Sink); ok {
		buf.Audit(t.Context(), Event{Name: EventAuthLogin, Outcome: OutcomeSuccess})
	}
	raw2, err := os.ReadFile(path) //nolint:gosec // G304: the path is a t.TempDir() file the test created.
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if len(decodeLines(t, string(raw2))) != 2 {
		t.Error("a closed sink wrote an event")
	}
}

// TestOpenStdoutAndOff checks the two remaining modes: stdout writes to the
// given writer and "off" records nothing at all.
func TestOpenStdoutAndOff(t *testing.T) {
	var buf bytes.Buffer
	auditor, closeFn, err := Open(config.AuditConfig{Mode: "stdout"}, &buf)
	if err != nil {
		t.Fatalf("Open stdout: %v", err)
	}
	if closeFn != nil {
		t.Error("stdout mode must not return a close function")
	}
	auditor.Audit(t.Context(), Event{Name: EventSecretBurned, Outcome: OutcomeSuccess})
	if got := len(decodeLines(t, buf.String())); got != 1 {
		t.Fatalf("stdout lines = %d, want 1", got)
	}

	off, offClose, err := Open(config.AuditConfig{Mode: "off"}, &buf)
	if err != nil {
		t.Fatalf("Open off: %v", err)
	}
	if offClose != nil {
		t.Error("off mode must not return a close function")
	}
	before := buf.Len()
	off.Audit(t.Context(), Event{Name: EventSecretRead, Outcome: OutcomeSuccess})
	if buf.Len() != before {
		t.Error("the no-op auditor wrote an event")
	}
}

// TestSinkClientIPIsOptIn checks that the client IP reaches an event only when
// the operator opted in (SEALBOX_AUDIT_IP): it is personal data.
func TestSinkClientIPIsOptIn(t *testing.T) {
	ctx := WithClientIP(context.Background(), "203.0.113.7")

	for _, tt := range []struct {
		name     string
		recordIP bool
		wantIP   bool
	}{
		{name: "off by default", recordIP: false, wantIP: false},
		{name: "opted in", recordIP: true, wantIP: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			opts := fixedOptions()
			opts.RecordIP = tt.recordIP
			NewSink(&buf, opts).Audit(ctx, Event{Name: EventSecretRead, Outcome: OutcomeSuccess})

			events := decodeLines(t, buf.String())
			ip, ok := events[0]["ip"]
			if ok != tt.wantIP {
				t.Fatalf("ip present = %v, want %v (%v)", ok, tt.wantIP, events[0])
			}
			if tt.wantIP && ip != "203.0.113.7" {
				t.Errorf("ip = %v", ip)
			}
		})
	}
}

// TestSinkConcurrent checks that concurrent events never interleave: one
// goroutine per event, and every line still parses on its own.
func TestSinkConcurrent(t *testing.T) {
	var buf bytes.Buffer
	sink := NewSink(&buf, fixedOptions())

	const n = 50
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			name := EventSecretRead
			if i%2 == 0 {
				name = EventSecretCreated
			}
			sink.Audit(t.Context(), Event{Name: name, Outcome: OutcomeSuccess})
		}(i)
	}
	wg.Wait()

	if got := len(decodeLines(t, buf.String())); got != n {
		t.Fatalf("lines = %d, want %d", got, n)
	}
}

// TestFuncAuditor checks the test adapter records what the handlers emit.
func TestFuncAuditor(t *testing.T) {
	var got []Event
	aud := Func(func(_ context.Context, e Event) { got = append(got, e) })
	aud.Audit(t.Context(), Event{Name: EventAuthLogin, Actor: "a@b.c", Outcome: OutcomeSuccess})
	if len(got) != 1 || got[0].Actor != "a@b.c" {
		t.Fatalf("got = %+v", got)
	}
}

// TestActorContext checks the actor survives a few context wraps, the way it
// travels from the auth middleware to the handlers.
func TestActorContext(t *testing.T) {
	ctx := WithClientIP(WithActor(context.Background(), "alice@example.com"), "203.0.113.7")
	if got := ActorFromContext(ctx); got != "alice@example.com" {
		t.Errorf("actor = %q", got)
	}
	if got := ClientIPFromContext(ctx); got != "203.0.113.7" {
		t.Errorf("ip = %q", got)
	}
	if got := ActorFromContext(context.Background()); got != "" {
		t.Errorf("actor without a value = %q, want empty", got)
	}
	if got := ClientIPFromContext(context.Background()); got != "" {
		t.Errorf("ip without a value = %q, want empty", got)
	}
}

// TestSinkDropsFailedReads asserts that failed reads never reach the log, so a
// guesser cannot grow it; every other failure (auth.denied) is still written.
func TestSinkDropsFailedReads(t *testing.T) {
	var buf bytes.Buffer
	s := NewSink(&buf, fixedOptions())
	s.Audit(t.Context(), Event{Name: EventSecretRead, Outcome: OutcomeFailure})
	s.Audit(t.Context(), Event{Name: EventRequestRead, Outcome: OutcomeFailure})
	s.Audit(t.Context(), Event{Name: EventSecretRead, Outcome: OutcomeSuccess})
	s.Audit(t.Context(), Event{Name: EventAuthDenied, Outcome: OutcomeFailure})
	events := decodeLines(t, buf.String())
	if len(events) != 2 {
		t.Fatalf("events = %d, want 2 (successful read and auth.denied): %s", len(events), buf.String())
	}
}
