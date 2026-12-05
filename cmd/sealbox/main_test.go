package main

import (
	"context"
	"io"
	"testing"
	"time"
)

func TestRunDrainDelaysShutdown(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())

	start := time.Now()
	runErr := make(chan error, 1)
	go func() {
		runErr <- run(ctx, func(string) string { return "" }, io.Discard)
	}()

	// Let the servers start listening.
	time.Sleep(50 * time.Millisecond)
	cancel()
	err := <-runErr
	elapsed := time.Since(start)

	if err != nil {
		t.Fatalf("run error: %v", err)
	}
	// Default drain is 5s; shutdown should happen after it.
	if elapsed < 4*time.Second {
		t.Errorf("shutdown took %v, expected at least 4s drain", elapsed)
	}
}

func TestRunCustomDrain(t *testing.T) {
	env := map[string]string{"SEALBOX_SHUTDOWN_DRAIN": "100"} // 100ms
	ctx, cancel := context.WithCancel(t.Context())

	start := time.Now()
	runErr := make(chan error, 1)
	go func() {
		runErr <- run(ctx, func(k string) string { return env[k] }, io.Discard)
	}()

	time.Sleep(50 * time.Millisecond)
	cancel()
	err := <-runErr
	elapsed := time.Since(start)

	if err != nil {
		t.Fatalf("run error: %v", err)
	}
	if elapsed < 150*time.Millisecond {
		t.Errorf("shutdown took %v, expected at least 150ms drain", elapsed)
	}
}

func TestRunConfigError(t *testing.T) {
	err := run(t.Context(), func(string) string { return "invalid" }, io.Discard)
	if err == nil {
		t.Fatal("expected config error")
	}
}
