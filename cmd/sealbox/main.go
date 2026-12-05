// Command sealbox runs the sealbox server.
package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/crstian19/sealbox/internal/config"
	"github.com/crstian19/sealbox/internal/server"
	"github.com/crstian19/sealbox/web"
)

// shutdownTimeout bounds the final http.Server.Shutdown after the drain
// window, so a stuck connection cannot keep the process alive forever.
const shutdownTimeout = 10 * time.Second

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := run(ctx, os.Getenv, os.Stdout); err != nil {
		slog.Error("sealbox stopped", "error", err)
		stop()
		os.Exit(1) //nolint:gocritic // exitAfterDefer is intentional: stop() runs first
	}
}

// run serves until ctx is cancelled. It is separate from main so tests can
// drive it with a context, env map and io.Writer. Shutdown order: mark
// /readyz unready, let in-flight requests finish for cfg.ShutdownDrain,
// then close listeners and wait for the servers to drain.
func run(ctx context.Context, getenv func(string) string, stdout io.Writer) error {
	cfg, err := config.Load(getenv)
	if err != nil {
		return err
	}
	logger := slog.New(slog.NewJSONHandler(stdout, &slog.HandlerOptions{Level: cfg.LogLevel}))
	slog.SetDefault(logger)

	h := server.New(cfg, logger, web.Handler())
	servers := []*http.Server{
		server.NewHTTPServer(cfg.Addr, h.Public, logger),
		server.NewHTTPServer(cfg.MetricsAddr, h.Metrics, logger),
	}

	// The first listener to fail cancels the group, which shuts every
	// server down through the drain below.
	g, gctx := errgroup.WithContext(ctx)
	for _, srv := range servers {
		g.Go(func() error {
			logger.Info("listening", "addr", srv.Addr)
			if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
				return err
			}
			return nil
		})
		g.Go(func() error {
			<-gctx.Done()
			h.BeginShutdown()
			logger.Info("draining", "window_ms", cfg.ShutdownDrain.Milliseconds())
			time.Sleep(cfg.ShutdownDrain) // drain window, not a poll
			shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(gctx), shutdownTimeout)
			defer cancel()
			return srv.Shutdown(shutdownCtx)
		})
	}
	if err := g.Wait(); err != nil {
		return err
	}
	logger.Info("stopped")
	return nil
}
