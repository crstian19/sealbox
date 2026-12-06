// Command sealbox runs the sealbox server.
package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"golang.org/x/sync/errgroup"

	"fmt"

	"github.com/crstian19/sealbox/internal/blob"
	"github.com/crstian19/sealbox/internal/blob/fsblob"
	"github.com/crstian19/sealbox/internal/blob/janitor"
	"github.com/crstian19/sealbox/internal/blob/s3blob"
	"github.com/crstian19/sealbox/internal/config"
	"github.com/crstian19/sealbox/internal/ratelimit"
	"github.com/crstian19/sealbox/internal/secret"
	"github.com/crstian19/sealbox/internal/server"
	"github.com/crstian19/sealbox/internal/store"
	"github.com/crstian19/sealbox/web"
)

// shutdownTimeout bounds http.Server.Shutdown after the drain window, so a
// stuck connection cannot keep the process alive forever.
const shutdownTimeout = 10 * time.Second

// realClock is the wall clock for the store.
type realClock struct{}

func (c realClock) Now() time.Time { return time.Now() }

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	// Once the first signal arrives, restore the default handlers: a second
	// Ctrl-C or SIGTERM during the drain kills the process at once.
	go func() {
		<-ctx.Done()
		stop()
	}()

	err := run(ctx, os.Getenv, os.Stdout)
	stop()
	if err != nil {
		slog.Error("sealbox stopped", "error", err)
		os.Exit(1)
	}
}

// run serves until ctx is cancelled or a listener fails. Shutdown order:
// /readyz turns 503, the drain window passes, then both servers shut down.
func run(ctx context.Context, getenv func(string) string, stdout io.Writer) error {
	cfg, err := config.Load(getenv)
	if err != nil {
		return err
	}
	logger := slog.New(slog.NewJSONHandler(stdout, &slog.HandlerOptions{Level: cfg.LogLevel}))

	// In-memory store: fine for development and tests, but data is lost
	// on restart. The Valkey backend (§6.1) is required for production.
	memStore := store.NewMemory(realClock{})

	secCfg := secret.Config{
		MaxTextBytes:      cfg.Secret.MaxTextBytes,
		DefaultViews:      cfg.Secret.DefaultViews,
		MaxViews:          cfg.Secret.MaxViews,
		DefaultExpiry:     cfg.Secret.DefaultExpiry,
		MaxExpiry:         cfg.Secret.MaxExpiry,
		MaxFailedAttempts: cfg.Secret.MaxFailedAttempts,
		MaxFileBytes:      cfg.Secret.MaxFileBytes,
		MaxUploadBytes:    cfg.Secret.MaxUploadBytes,
		MaxFiles:          cfg.Secret.MaxFiles,
	}

	// Log a startup warning: the in-memory store loses data on restart.
	// No store id, secret id or token appears in this log.
	logger.Warn("in-memory store: data is lost on restart, use Valkey for production", "addr", cfg.Addr)

	// Request limits (§9). In memory for now: each replica counts on its
	// own, so the effective limit grows with the replica count.
	rl := ratelimit.NewMemLimiter(realClock{}, cfg.RateLimit.MaxKeys)
	rlCfg := secret.RateLimitConfig{
		CreatePerIP:          cfg.RateLimit.CreatePerIP,
		PendingPerIP:         cfg.RateLimit.PendingPerIP,
		ReadPerMinute:        cfg.RateLimit.ReadPerMinute,
		FailedReadsPerMinute: cfg.RateLimit.FailedReadsPerMinute,
		MetaPerMinute:        cfg.RateLimit.MetaPerMinute,
		PendingTTL:           store.PendingTTL,
		TrustedProxies:       cfg.RateLimit.TrustedProxies,
	}

	// Blob store (§6.2): use the configured backend.
	var blobStore blob.Store
	switch cfg.Blob.Backend {
	case "fs":
		blobStore = fsblob.New(cfg.Blob.Dir)
	case "s3":
		blobStore, err = s3blob.New(s3blob.Config{
			Endpoint:  cfg.Blob.S3.Endpoint,
			Bucket:    cfg.Blob.S3.Bucket,
			Region:    cfg.Blob.S3.Region,
			AccessKey: cfg.Blob.S3.AccessKey,
			SecretKey: cfg.Blob.S3.SecretKey,
			UseSSL:    cfg.Blob.S3.UseSSL,
		})
		if err != nil {
			return err
		}
	default:
		return fmt.Errorf("unknown blob backend: %s", cfg.Blob.Backend)
	}
	h := server.New(server.Deps{
		Logger:          logger,
		SPA:             web.Handler(),
		Store:           memStore,
		SecretConfig:    &secCfg,
		RateLimiter:     rl,
		RateLimitConfig: rlCfg,
		BlobStore:       blobStore,
	})

	servers := []*http.Server{
		server.NewHTTPServer(cfg.Addr, h.Public, logger),
		server.NewHTTPServer(cfg.MetricsAddr, h.Metrics, logger),
	}

	// Bind before logging "listening", so a taken port fails fast and the
	// log never claims a listener that does not exist.
	var lc net.ListenConfig
	listeners := make([]net.Listener, 0, len(servers))
	for _, srv := range servers {
		ln, err := lc.Listen(ctx, "tcp", srv.Addr)
		if err != nil {
			for _, l := range listeners {
				_ = l.Close()
			}
			return err
		}
		listeners = append(listeners, ln)
	}

	g, gctx := errgroup.WithContext(ctx)

	// janitor sweep (§6.2): starts with the errgroup, stops when the context
	// is cancelled. Interval from SEALBOX_JANITOR_INTERVAL (default 5 min).
	jan := janitor.New(blobStore, memStore, cfg.Blob.JanitorInterval, logger)
	jan.Start()
	defer jan.Stop()

	for i, srv := range servers {
		ln := listeners[i]
		logger.Info("listening", "addr", ln.Addr().String())
		g.Go(func() error {
			if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
				return err
			}
			return nil
		})
	}
	g.Go(func() error {
		<-gctx.Done()
		h.BeginShutdown()
		logger.Info("draining", "window", cfg.ShutdownDrain.String())
		// Only a cancelled parent context (a signal) gets the drain window; a
		// failed listener shuts down at once.
		if ctx.Err() != nil {
			time.Sleep(cfg.ShutdownDrain)
		}
		shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(gctx), shutdownTimeout)
		defer cancel()
		errs := make([]error, 0, len(servers))
		for _, srv := range servers {
			errs = append(errs, srv.Shutdown(shutdownCtx))
		}
		return errors.Join(errs...)
	})

	if err := g.Wait(); err != nil {
		return err
	}
	logger.Info("stopped")
	return nil
}
