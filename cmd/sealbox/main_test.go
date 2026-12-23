package main

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/crstian19/sealbox/internal/blob/fsblob"
)

// syncBuffer lets the test read the logs while run is still writing them.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// keepDefaultLogger restores the global logger when the test ends, since run
// makes its injected logger the default.
func keepDefaultLogger(t *testing.T) {
	t.Helper()
	prev := slog.Default()
	t.Cleanup(func() { slog.SetDefault(prev) })
}

func envOf(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

// listeningAddrs waits for both "listening" lines and returns their addresses.
func listeningAddrs(t *testing.T, logs *syncBuffer) []string {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		var addrs []string
		for _, line := range strings.Split(logs.String(), "\n") {
			var e struct{ Msg, Addr string }
			if json.Unmarshal([]byte(line), &e) == nil && e.Msg == "listening" {
				addrs = append(addrs, e.Addr)
			}
		}
		if len(addrs) == 2 {
			return addrs
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("server did not start; logs:\n%s", logs.String())
	return nil
}

func TestRunServesAndDrains(t *testing.T) {
	keepDefaultLogger(t)
	const drain = 300 * time.Millisecond
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	logs := &syncBuffer{}
	done := make(chan error, 1)
	go func() {
		done <- run(ctx, envOf(map[string]string{
			"SEALBOX_ADDR":           "127.0.0.1:0",
			"SEALBOX_METRICS_ADDR":   "127.0.0.1:0",
			"SEALBOX_SHUTDOWN_DRAIN": drain.String(),
			"SEALBOX_DEV":            "true",
		}), logs)
	}()
	addrs := listeningAddrs(t, logs)

	client := &http.Client{Timeout: 2 * time.Second}
	readyz := func() int {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+addrs[0]+"/readyz", nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := client.Do(req)
		if err != nil {
			return -1
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	if got := readyz(); got != http.StatusOK {
		t.Fatalf("readyz before shutdown = %d, want 200", got)
	}

	start := time.Now()
	cancel()
	// During the drain the listener is still open and readyz says 503.
	deadline := time.Now().Add(drain / 2)
	for readyz() != http.StatusServiceUnavailable {
		if time.Now().After(deadline) {
			t.Fatal("readyz never turned 503 during the drain")
		}
		time.Sleep(5 * time.Millisecond)
	}

	if err := <-done; err != nil {
		t.Fatalf("run returned %v, want nil", err)
	}
	if elapsed := time.Since(start); elapsed < drain {
		t.Fatalf("run returned after %v, before the %v drain", elapsed, drain)
	}
}

func TestRunPortTaken(t *testing.T) {
	keepDefaultLogger(t)
	var lc net.ListenConfig
	taken, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = taken.Close() }()

	done := make(chan error, 1)
	go func() {
		done <- run(t.Context(), envOf(map[string]string{
			"SEALBOX_ADDR":         taken.Addr().String(),
			"SEALBOX_METRICS_ADDR": "127.0.0.1:0",
			"SEALBOX_DEV":          "true",
		}), &syncBuffer{})
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("run returned nil with the port taken")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("run hung with the port taken")
	}
}

func TestRunInvalidConfig(t *testing.T) {
	err := run(t.Context(), envOf(map[string]string{"SEALBOX_LOG_LEVEL": "loud"}), &syncBuffer{})
	if err == nil {
		t.Fatal("run returned nil for an invalid config")
	}
}

// TestRunNoValkeyNoDevErrors asserts run fails with the exact config error
// when neither SEALBOX_VALKEY_URL nor SEALBOX_DEV is set.
func TestRunNoValkeyNoDevErrors(t *testing.T) {
	err := run(t.Context(), envOf(map[string]string{
		"SEALBOX_ADDR":         "127.0.0.1:0",
		"SEALBOX_METRICS_ADDR": "127.0.0.1:0",
	}), &syncBuffer{})
	if err == nil {
		t.Fatal("run returned nil without SEALBOX_VALKEY_URL or SEALBOX_DEV")
	}
	if !strings.Contains(err.Error(), "set SEALBOX_VALKEY_URL, or SEALBOX_DEV=true for the in-memory store") {
		t.Fatalf("error %q does not name the missing variables", err)
	}
}

// TestRunDevInMemoryStarts asserts the in-memory store path (SEALBOX_DEV=true)
// serves /readyz 200 with no Valkey.
func TestRunDevInMemoryStarts(t *testing.T) {
	keepDefaultLogger(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	logs := &syncBuffer{}
	done := make(chan error, 1)
	go func() {
		done <- run(ctx, envOf(map[string]string{
			"SEALBOX_ADDR":           "127.0.0.1:0",
			"SEALBOX_METRICS_ADDR":   "127.0.0.1:0",
			"SEALBOX_SHUTDOWN_DRAIN": "0s",
			"SEALBOX_DEV":            "true",
		}), logs)
	}()
	addrs := listeningAddrs(t, logs)
	client := &http.Client{Timeout: 2 * time.Second}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+addrs[0]+"/readyz", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("readyz = %d, want 200", resp.StatusCode)
	}
	// Packages log through the slog default, so run must have set it.
	slog.Error("probe")
	if !strings.Contains(logs.String(), `"level":"ERROR","msg":"probe"`) {
		t.Fatalf("the default logger does not write JSON to stdout:\n%s", logs.String())
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("run returned %v, want nil", err)
	}
}

// TestRunWarnsOnMaxFailedAttempts asserts the server warns at startup that an
// enabled max_failed_attempts lets anyone who learns a secret id burn it (the
// T2 trade-off), and stays silent when the feature is off.
func TestRunWarnsOnMaxFailedAttempts(t *testing.T) {
	start := func(t *testing.T, extra map[string]string) string {
		t.Helper()
		keepDefaultLogger(t)
		ctx, cancel := context.WithCancel(t.Context())
		t.Cleanup(cancel)
		logs := &syncBuffer{}
		done := make(chan error, 1)
		env := map[string]string{
			"SEALBOX_ADDR":           "127.0.0.1:0",
			"SEALBOX_METRICS_ADDR":   "127.0.0.1:0",
			"SEALBOX_SHUTDOWN_DRAIN": "0s",
			"SEALBOX_DEV":            "true",
		}
		for k, v := range extra {
			env[k] = v
		}
		go func() { done <- run(ctx, envOf(env), logs) }()
		listeningAddrs(t, logs)
		cancel()
		if err := <-done; err != nil {
			t.Fatalf("run returned %v, want nil", err)
		}
		return logs.String()
	}

	const warn = "SEALBOX_MAX_FAILED_ATTEMPTS is set"

	if on := start(t, map[string]string{"SEALBOX_MAX_FAILED_ATTEMPTS": "5"}); !strings.Contains(on, warn) {
		t.Errorf("with the feature on, logs missing the burn-by-id warning:\n%s", on)
	}
	if off := start(t, nil); strings.Contains(off, warn) {
		t.Errorf("with the feature off, logs should not warn:\n%s", off)
	}
}

// TestRunTextOnlyStartsWithoutBlobBackend asserts that with SEALBOX_MAX_FILES=0
// and no blob env var the server starts with no blob store or janitor and
// reports the file limit as zero.
func TestRunTextOnlyStartsWithoutBlobBackend(t *testing.T) {
	keepDefaultLogger(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	logs := &syncBuffer{}
	done := make(chan error, 1)
	go func() {
		done <- run(ctx, envOf(map[string]string{
			"SEALBOX_ADDR":           "127.0.0.1:0",
			"SEALBOX_METRICS_ADDR":   "127.0.0.1:0",
			"SEALBOX_SHUTDOWN_DRAIN": "0s",
			"SEALBOX_DEV":            "true",
			"SEALBOX_MAX_FILES":      "0",
		}), logs)
	}()
	addrs := listeningAddrs(t, logs)
	client := &http.Client{Timeout: 2 * time.Second}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+addrs[0]+"/api/limits", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("limits status = %d, want 200", resp.StatusCode)
	}
	var limits struct {
		MaxFiles int `json:"max_files"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&limits); err != nil {
		t.Fatalf("decode limits: %v", err)
	}
	if limits.MaxFiles != 0 {
		t.Fatalf("max_files = %d, want 0", limits.MaxFiles)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("run returned %v, want nil", err)
	}
}

// TestRunClosedValkeyPortFails asserts that an unreachable Valkey stops
// startup with an error instead of serving a store that cannot work.
func TestRunClosedValkeyPortFails(t *testing.T) {
	keepDefaultLogger(t)
	// Grab a free port, then close the listener so nothing serves it.
	var lc net.ListenConfig
	l, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closedAddr := l.Addr().String()
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)
	go func() {
		done <- run(t.Context(), envOf(map[string]string{
			"SEALBOX_ADDR":         "127.0.0.1:0",
			"SEALBOX_METRICS_ADDR": "127.0.0.1:0",
			"SEALBOX_VALKEY_URL":   "redis://user:hunter2@" + closedAddr + "/0",
		}), &syncBuffer{})
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("run returned nil with Valkey unreachable")
		}
		if strings.Contains(err.Error(), "hunter2") {
			t.Fatalf("error leaks the Valkey password: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("run hung with Valkey unreachable")
	}
}

// TestWarnSmallVolume: a stored-bytes cap that does not fit the disk is said at
// start, because uploads would fill the disk before the cap refuses them.
func TestWarnSmallVolume(t *testing.T) {
	files := fsblob.New(t.TempDir())
	size, err := files.Capacity()
	if err != nil || size == 0 {
		t.Fatalf("capacity = %d, %v", size, err)
	}
	for _, tt := range []struct {
		name  string
		limit uint64
		warn  bool
	}{{"fits", size, false}, {"larger", size + 1, true}, {"off", 0, true}} {
		t.Run(tt.name, func(t *testing.T) {
			var logs bytes.Buffer
			warnSmallVolume(slog.New(slog.NewJSONHandler(&logs, nil)), files, tt.limit)
			if got := strings.Contains(logs.String(), "SEALBOX_MAX_STORED_BYTES"); got != tt.warn {
				t.Fatalf("warned = %v, want %v: %s", got, tt.warn, logs.String())
			}
		})
	}
}
