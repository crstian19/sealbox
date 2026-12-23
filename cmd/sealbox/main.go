// Command sealbox runs the sealbox server.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/valkey-io/valkey-go"
	"golang.org/x/sync/errgroup"

	"github.com/crstian19/sealbox/internal/admin"
	"github.com/crstian19/sealbox/internal/audit"
	"github.com/crstian19/sealbox/internal/auth"
	"github.com/crstian19/sealbox/internal/blob"
	"github.com/crstian19/sealbox/internal/blob/fsblob"
	"github.com/crstian19/sealbox/internal/blob/janitor"
	"github.com/crstian19/sealbox/internal/blob/s3blob"
	"github.com/crstian19/sealbox/internal/config"
	"github.com/crstian19/sealbox/internal/ratelimit"
	"github.com/crstian19/sealbox/internal/ratelimit/valkeylimit"
	"github.com/crstian19/sealbox/internal/server"
	"github.com/crstian19/sealbox/internal/store"
	"github.com/crstian19/sealbox/internal/store/valkeystore"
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

	if len(os.Args) > 1 && os.Args[1] == "admin" {
		if code := admin.Run(ctx, os.Args[2:], os.Getenv, os.Stdout, os.Stderr); code != 0 {
			os.Exit(code)
		}
		return
	}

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
	slog.SetDefault(logger)

	// Audit log (§10): off unless SEALBOX_AUDIT says otherwise. It records who
	// did what, never anything that helps read a secret.
	auditor, auditClose, err := audit.Open(cfg.Audit, stdout)
	if err != nil {
		return err
	}
	if auditClose != nil {
		defer func() { _ = auditClose() }()
	}
	if cfg.Audit.Mode != "off" {
		logger.Info("audit log", "mode", cfg.Audit.Mode, "record_ip", cfg.Audit.RecordIP)
	}

	// max_failed_attempts burns a secret after N wrong read tokens. A wrong
	// token needs only the secret id, which travels in the URL path and so
	// reaches access logs and proxies, not the link key in the fragment. Anyone
	// who learns the id can therefore trigger the burn, so threat T2 ("someone
	// with only the id cannot burn") does not hold while this is on. Warn the
	// operator who turned it on.
	if cfg.Secret.MaxFailedAttempts > 0 {
		logger.Warn("secret: SEALBOX_MAX_FAILED_ATTEMPTS is set, so anyone who learns a secret's id (from access logs or a proxy) can burn it with wrong read attempts, not only the link holder", "max_failed_attempts", cfg.Secret.MaxFailedAttempts)
	}

	// Valkey is the production store (§6.1). The URL may carry credentials;
	// only its scheme and host are logged, never the URL itself.
	var vkClient valkey.Client
	var readyFn func(context.Context) error

	if cfg.ValkeyURL != "" {
		opt, err := valkey.ParseURL(cfg.ValkeyURL)
		if err != nil {
			// config.Load already rejected invalid URLs; this is unreachable.
			return err
		}
		// Use every option the URL carries (TLS for rediss://, user,
		// password, database). NewClient dials at once and discovers
		// Cluster mode by itself, so an unreachable Valkey fails here and
		// the orchestrator restarts the pod instead of serving 503s.
		vkClient, err = valkey.NewClient(opt)
		if err != nil {
			return fmt.Errorf("valkey: cannot connect to %s: %w", opt.InitAddress[0], err)
		}
		client := vkClient // pinned for the closure below
		readyFn = func(ctx context.Context) error {
			return client.Do(ctx, client.B().Ping().Build()).Error()
		}
		logger.Info("store: valkey", "host", opt.InitAddress[0])

		// A policy that can evict a key can drop a live secret or the
		// tombstone of a burned one (§6.1). Only noeviction is safe: the store
		// puts a TTL on every key, so a volatile-* policy can evict them too.
		policy, err := valkeystore.ReadEvictionPolicy(ctx, vkClient)
		switch {
		case err != nil:
			// Managed services rename or block CONFIG. The deployment may be
			// fine, so warn and keep serving instead of refusing to start.
			logger.Warn("store: cannot read the Valkey eviction policy; set maxmemory-policy noeviction yourself", "error", err)
		case policy.Safe():
			logger.Info("store: valkey eviction policy", "maxmemory_policy", policy.MaxmemoryPolicy, "maxmemory", policy.Maxmemory)
		default:
			if err := policy.Check(cfg.ValkeyAllowEviction); err != nil {
				vkClient.Close()
				return err
			}
			logger.Warn("store: Valkey may evict live secrets; SEALBOX_VALKEY_ALLOW_EVICTION is set", "maxmemory_policy", policy.MaxmemoryPolicy, "maxmemory", policy.Maxmemory)
		}
		if err == nil && policy.Maxmemory == 0 {
			// Creation stops at a share of maxmemory (§9), so without one secrets
			// can take all the memory the server has.
			logger.Warn("store: Valkey has no maxmemory, so nothing stops secrets from filling its memory; set one")
		}
	} else {
		// In-memory store: only allowed when SEALBOX_DEV=true (config.Load
		// rejects the combination otherwise). Data is lost on restart.
		logger.Warn("store: in-memory (SEALBOX_DEV), data is lost on restart")
		readyFn = func(context.Context) error { return nil }
	}

	// One store serves the API and the janitor: the janitor deletes every blob
	// whose secret this store does not know, so they must never differ. The
	// secret and the request backend share the global account of declared
	// padded bytes (§9 SEALBOX_MAX_STORED_BYTES): one key in Valkey, one ledger
	// passed to both in memory.
	maxStoredBytes := uint64(cfg.MaxStoredBytes) //nolint:gosec // loadStoreLimits keeps it non-negative
	var st store.Store
	var reqStore store.RequestStore
	if vkClient != nil {
		st = valkeystore.NewWithMaxStoredBytes(vkClient, realClock{}, maxStoredBytes)
		reqStore = valkeystore.NewRequestsWithMaxStoredBytes(vkClient, realClock{}, maxStoredBytes)
	} else {
		stored := store.NewStoredBytes(maxStoredBytes)
		st = store.NewMemoryWithStoredBytes(realClock{}, stored)
		reqStore = store.NewRequestMemoryWithStoredBytes(realClock{}, stored)
	}

	// Request limits (§9). The counters live where the store lives: with a
	// Valkey store every replica counts against one set of limits, and with the
	// in-memory store (SEALBOX_DEV) each process keeps its own, which is fine for
	// one process and tests.
	var rl ratelimit.Limiter
	if vkClient != nil {
		rl = valkeylimit.New(vkClient, realClock{})
	} else {
		rl = ratelimit.NewMemLimiter(realClock{}, cfg.RateLimitMaxKeys)
	}

	// Blob store (§6.2): use the configured backend. Files off with no blob
	// setting leaves Backend empty: no store, no janitor.
	var blobStore blob.Store
	switch cfg.Blob.Backend {
	case "":
		logger.Info("blob store: disabled (SEALBOX_MAX_FILES=0)")
	case "fs":
		files := fsblob.New(cfg.Blob.Dir)
		warnSmallVolume(logger, files, maxStoredBytes)
		blobStore = files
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
	// Auth: build the session store (Valkey in production, memory in dev) and
	// the auth config. Auth is off by default.
	var authCfg *auth.Auth
	if cfg.Auth.AuthMode != "off" {
		var sessionStore auth.SessionStore
		if vkClient != nil {
			sessionStore = auth.NewValkeyStore(vkClient, cfg.Auth.SessionTTL, config.SessionIdleTimeout, realClock{}.Now)
		} else {
			sessionStore = auth.NewMemStore(cfg.Auth.SessionTTL, config.SessionIdleTimeout, realClock{}.Now)
		}
		authCfg = &auth.Auth{
			Mode:           cfg.Auth.AuthMode,
			OidcIssuer:     cfg.Auth.OIDCIssuer,
			OidcClient:     cfg.Auth.OIDCClientID,
			OidcSecret:     cfg.Auth.OIDCClientSecret,
			OidcScopes:     cfg.Auth.OIDCScopes,
			PublicURL:      cfg.Auth.PublicURL,
			SessionKey:     cfg.Auth.SessionKey,
			SessionTTL:     cfg.Auth.SessionTTL,
			SessionIdle:    config.SessionIdleTimeout,
			SessionStore:   sessionStore,
			GitHubID:       cfg.Auth.GitHubClientID,
			GitHubSecret:   cfg.Auth.GitHubClientSecret,
			GitHubURL:      cfg.Auth.GitHubURL,
			GitHubAPIURL:   cfg.Auth.GitHubAPIURL,
			GitHubOrgs:     cfg.Auth.GitHubOrgs,
			GitHubAllowAny: cfg.Auth.GitHubAllowAny,
			AllowedDomains: cfg.Auth.AllowedDomains,
			Dev:            cfg.Dev,
		}
	}

	h := server.New(server.Deps{
		Logger:          logger,
		SPA:             web.Handler(),
		Store:           st,
		SecretConfig:    &cfg.Secret,
		RequestStore:    reqStore,
		RequestConfig:   &cfg.Request,
		Brand:           cfg.Brand,
		Ready:           readyFn,
		RateLimiter:     rl,
		RateLimitConfig: cfg.RateLimit,
		BlobStore:       blobStore,
		Auth:            authCfg,
		CreateAllowed:   cfg.Networks.CreateAllowed,
		Auditor:         auditor,
		PublicURL:       cfg.Auth.PublicURL,
		Dev:             cfg.Dev,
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
	// With no blob backend (files off and nothing configured) there is
	// nothing to sweep.
	var jan *janitor.Janitor
	if blobStore != nil {
		jan = janitor.New(blobStore, st, reqStore, cfg.Blob.JanitorInterval, logger)
		jan.Start()
		defer jan.Stop()
	}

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
		// Stop the janitor before the client closes: a sweep in flight would
		// otherwise fail every store and blob call against a closed client,
		// and it would keep the pod terminating until its own timeout.
		if jan != nil {
			jan.Stop()
		}
		// Close the Valkey client only after the HTTP servers and the janitor
		// stopped: a pending request may still reach the store while they
		// serve.
		if vkClient != nil {
			vkClient.Close()
		}
		return errors.Join(errs...)
	})

	if err := g.Wait(); err != nil {
		return err
	}
	logger.Info("stopped")
	return nil
}

// warnSmallVolume says at start that uploads can fill the disk before the
// stored-bytes cap refuses them. It only warns: the disk may be shared, grown
// later or limited by something this process cannot see.
func warnSmallVolume(logger *slog.Logger, files *fsblob.Store, maxStoredBytes uint64) {
	size, err := files.Capacity()
	if err != nil {
		// The first upload reports a directory that does not work.
		return
	}
	if maxStoredBytes == 0 || maxStoredBytes > size {
		logger.Warn("blob: the disk is smaller than SEALBOX_MAX_STORED_BYTES, uploads can fill it",
			"max_stored_bytes", maxStoredBytes, "disk_bytes", size)
	}
}
