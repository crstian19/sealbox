// Package config loads sealbox settings from environment variables.
package config

import (
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/valkey-io/valkey-go"

	"github.com/crstian19/sealbox/internal/store"
)

// SecretConfig holds the secret limits from the protocol spec §9, loaded from env
// vars. Values are validated to [1, hard max] at startup.
type SecretConfig struct {
	// MaxTextBytes is the maximum plaintext text size in bytes
	// (default 65536, hard max 1048576). SEALBOX_MAX_TEXT_BYTES.
	MaxTextBytes int
	// DefaultViews is the default view count for new secrets
	// (default 1, hard max 1000). SEALBOX_DEFAULT_VIEWS.
	DefaultViews int
	// MaxViews is the maximum view count for new secrets
	// (hard max 1000). SEALBOX_MAX_VIEWS.
	MaxViews int
	// DefaultExpiry is the default lifetime of a secret
	// (default 24h, hard max 30d). SEALBOX_DEFAULT_EXPIRY as a Go duration.
	DefaultExpiry time.Duration
	// MaxExpiry is the maximum lifetime of a secret
	// (hard max 30d). SEALBOX_MAX_EXPIRY as a Go duration.
	MaxExpiry time.Duration
	// MaxFailedAttempts is the maximum failed read attempts before burn
	// (0 = off, hard max 20). SEALBOX_MAX_FAILED_ATTEMPTS.
	MaxFailedAttempts int
	// MaxFileBytes bounds the plaintext size of one file (§9, default 100 MiB,
	// hard max 1 GiB). SEALBOX_MAX_FILE_BYTES.
	MaxFileBytes int64
	// MaxUploadBytes bounds the total declared padded size per secret
	// (§9, default 128 MiB, hard max 2 GiB). SEALBOX_MAX_UPLOAD_BYTES.
	MaxUploadBytes int64
	// MaxFiles bounds the declared file count (§9, default 10, hard max 50).
	// SEALBOX_MAX_FILES.
	MaxFiles int
}

// BlobConfig holds the blob store settings (§6.2), loaded from env vars.
type BlobConfig struct {
	// Backend is the blob store backend: "fs" or "s3".
	Backend string
	// Dir is the root directory for the fs backend.
	Dir string
	// S3 holds the S3 backend parameters.
	S3 S3Config
	// JanitorInterval is the sweep interval (default 5 minutes, 0 = disabled).
	JanitorInterval time.Duration
}

// S3Config holds the S3 connection parameters (§6.2). Never log keys.
type S3Config struct {
	Endpoint  string
	Bucket    string
	Region    string
	AccessKey string
	SecretKey string
	UseSSL    bool
}

// Config holds every runtime setting. Values come from env vars only.
type Config struct {
	// Addr is the listen address, from SEALBOX_ADDR (default ":8080").
	Addr string
	// MetricsAddr is the Prometheus listener, from SEALBOX_METRICS_ADDR
	// (default ":9090"). It is separate so /metrics never rides the ingress.
	MetricsAddr string
	// LogLevel is from SEALBOX_LOG_LEVEL: debug, info, warn or error (default info).
	LogLevel slog.Level
	// ShutdownDrain is how long /readyz answers 503 before the listeners
	// close, so the load balancer stops routing to this replica first. From
	// SEALBOX_SHUTDOWN_DRAIN as a Go duration (default 5s, at most 60s).
	ShutdownDrain time.Duration
	// ValkeyURL is the Valkey connection URL, from SEALBOX_VALKEY_URL
	// (redis://, rediss://, valkey:// or valkeys://; may carry user,
	// password and database). When empty the store must be the in-memory one,
	// which main only allows with Dev set. Never logged: it can carry a password.
	ValkeyURL string
	// Dev allows the in-memory store without Valkey, from SEALBOX_DEV
	// (default false). The in-memory store loses data on restart, so it is a
	// development and test switch only.
	Dev bool
	// Secret holds the secret limits (§9). Always populated with defaults.
	Secret SecretConfig
	// RateLimit holds the request limits (§9). Always populated with defaults.
	RateLimit RateLimitConfig
	// Blob holds the blob store settings (§6.2). Always populated with defaults.
	Blob BlobConfig
}

// RateLimitConfig holds the §9 request limits. Each value is validated
// against [1, hard max] at startup.
type RateLimitConfig struct {
	CreatePerIP          int            // SEALBOX_CREATE_PER_IP, per hour (default 30, max 1000)
	PendingPerIP         int            // SEALBOX_PENDING_PER_IP, concurrent (default 5, max 100)
	ReadPerMinute        int            // SEALBOX_READ_PER_MINUTE, per token and IP (default 10, max 1000)
	FailedReadsPerMinute int            // SEALBOX_FAILED_READS_PER_MINUTE, per id (default 5, max 100)
	MetaPerMinute        int            // SEALBOX_META_PER_MINUTE, per IP (default 60, max 10000)
	MaxKeys              int            // SEALBOX_RATELIMIT_MAX_KEYS, in-memory cap (default 100000)
	TrustedProxies       []netip.Prefix // SEALBOX_TRUSTED_PROXIES, CIDRs allowed to set X-Forwarded-For
}

// Load builds a Config from getenv (os.Getenv in production), so tests never
// touch the real environment. A set but invalid value is an error: a typo
// must not silently fall back to a default.
func Load(getenv func(string) string) (Config, error) {
	cfg := Config{Addr: ":8080", MetricsAddr: ":9090", LogLevel: slog.LevelInfo, ShutdownDrain: 5 * time.Second}
	// §9 defaults: one view out of at most 100, 24 h out of at most 7 days.
	cfg.Secret = SecretConfig{MaxTextBytes: 65536, DefaultViews: 1, MaxViews: 100, DefaultExpiry: 24 * time.Hour, MaxExpiry: 7 * 24 * time.Hour, MaxFailedAttempts: 0, MaxFileBytes: 100 << 20, MaxUploadBytes: 128 << 20, MaxFiles: 10}

	if v := getenv("SEALBOX_ADDR"); v != "" {
		if _, _, err := net.SplitHostPort(v); err != nil {
			return Config{}, fmt.Errorf("SEALBOX_ADDR %q: %w", v, err)
		}
		cfg.Addr = v
	}

	if v := getenv("SEALBOX_METRICS_ADDR"); v != "" {
		if _, _, err := net.SplitHostPort(v); err != nil {
			return Config{}, fmt.Errorf("SEALBOX_METRICS_ADDR %q: %w", v, err)
		}
		cfg.MetricsAddr = v
	}
	// Port 0 asks the kernel for a free port, so equal ":0" values are fine.
	if cfg.MetricsAddr == cfg.Addr && !strings.HasSuffix(cfg.Addr, ":0") {
		return Config{}, fmt.Errorf("SEALBOX_METRICS_ADDR must differ from SEALBOX_ADDR (%q)", cfg.Addr)
	}

	if v := getenv("SEALBOX_SHUTDOWN_DRAIN"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil {
			return Config{}, fmt.Errorf("SEALBOX_SHUTDOWN_DRAIN %q: %w", v, err)
		}
		if d < 0 || d > time.Minute {
			return Config{}, fmt.Errorf("SEALBOX_SHUTDOWN_DRAIN %q: want 0s to 60s", v)
		}
		cfg.ShutdownDrain = d
	}

	if v := getenv("SEALBOX_LOG_LEVEL"); v != "" {
		switch strings.ToLower(v) {
		case "debug":
			cfg.LogLevel = slog.LevelDebug
		case "info":
			cfg.LogLevel = slog.LevelInfo
		case "warn":
			cfg.LogLevel = slog.LevelWarn
		case "error":
			cfg.LogLevel = slog.LevelError
		default:
			return Config{}, fmt.Errorf("SEALBOX_LOG_LEVEL %q: want debug, info, warn or error", v)
		}
	}

	if v := getenv("SEALBOX_VALKEY_URL"); v != "" {
		// Parse the URL with the Valkey client's own parser so the accepted
		// schemes (redis, rediss, valkey, valkeys, unix), credentials and
		// database number are exactly the ones the client understands.
		// The error text never echoes the URL, which can carry a password.
		if _, err := valkey.ParseURL(v); err != nil {
			return Config{}, fmt.Errorf("SEALBOX_VALKEY_URL is invalid: %w", err)
		}
		cfg.ValkeyURL = v
	}

	if v := getenv("SEALBOX_DEV"); v != "" {
		switch strings.ToLower(v) {
		case "1", "true", "yes", "on":
			cfg.Dev = true
		case "0", "false", "no", "off":
			cfg.Dev = false
		default:
			return Config{}, fmt.Errorf("SEALBOX_DEV %q: want a boolean", v)
		}
	}

	if cfg.ValkeyURL == "" && !cfg.Dev {
		return Config{}, fmt.Errorf("set SEALBOX_VALKEY_URL, or SEALBOX_DEV=true for the in-memory store")
	}

	cfg.RateLimit = RateLimitConfig{CreatePerIP: 30, PendingPerIP: 5, ReadPerMinute: 10, FailedReadsPerMinute: 5, MetaPerMinute: 60, MaxKeys: 100_000}
	if err := loadRateLimits(getenv, &cfg.RateLimit); err != nil {
		return Config{}, err
	}
	if err := loadSecretLimits(getenv, &cfg.Secret); err != nil {
		return Config{}, err
	}
	if err := validateSecretConfig(cfg.Secret); err != nil {
		return Config{}, err
	}
	if err := loadBlobConfig(getenv, &cfg.Blob); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// loadBlobConfig reads the blob store env vars (§6.2) and validates them at
// startup: SEALBOX_BLOB_BACKEND is "fs" or "s3" (default "fs"); a set
// SEALBOX_BLOB_DIR must be an absolute path to an existing, writable
// directory; the s3 backend requires endpoint and bucket;
// SEALBOX_JANITOR_INTERVAL must parse and be within [0, 1h], where 0
// disables the sweep.
func loadBlobConfig(getenv func(string) string, bc *BlobConfig) error {
	bc.Backend = getenv("SEALBOX_BLOB_BACKEND")
	if bc.Backend == "" {
		bc.Backend = "fs"
	}
	if bc.Backend != "fs" && bc.Backend != "s3" {
		return fmt.Errorf("SEALBOX_BLOB_BACKEND %q: want fs or s3", bc.Backend)
	}
	bc.Dir = getenv("SEALBOX_BLOB_DIR")
	if bc.Dir != "" {
		if !filepath.IsAbs(bc.Dir) {
			return fmt.Errorf("SEALBOX_BLOB_DIR %q: must be an absolute path", bc.Dir)
		}
		fi, err := os.Stat(bc.Dir)
		if err != nil {
			return fmt.Errorf("SEALBOX_BLOB_DIR %q: %w", bc.Dir, err)
		}
		if !fi.IsDir() {
			return fmt.Errorf("SEALBOX_BLOB_DIR %q: not a directory", bc.Dir)
		}
		// Probe writability: create and immediately remove a temp file.
		// Opening the directory itself with O_WRONLY returns EISDIR.
		probe, err := os.CreateTemp(bc.Dir, ".sealbox-writable-*")
		if err != nil {
			return fmt.Errorf("SEALBOX_BLOB_DIR %q: not writable: %w", bc.Dir, err)
		}
		name := probe.Name()
		_ = probe.Close()
		_ = os.Remove(name)
	}
	bc.S3 = S3Config{
		Endpoint:  getenv("SEALBOX_S3_ENDPOINT"),
		Bucket:    getenv("SEALBOX_S3_BUCKET"),
		Region:    getenv("SEALBOX_S3_REGION"),
		AccessKey: getenv("SEALBOX_S3_ACCESS_KEY"),
		SecretKey: getenv("SEALBOX_S3_SECRET_KEY"),
		UseSSL:    getenv("SEALBOX_S3_USE_SSL") != "false",
	}
	if bc.Backend == "s3" {
		if bc.S3.Endpoint == "" {
			return fmt.Errorf("SEALBOX_S3_ENDPOINT is required for the s3 backend")
		}
		if bc.S3.Bucket == "" {
			return fmt.Errorf("SEALBOX_S3_BUCKET is required for the s3 backend")
		}
	}
	bc.JanitorInterval = 5 * time.Minute
	if v := getenv("SEALBOX_JANITOR_INTERVAL"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil {
			return fmt.Errorf("SEALBOX_JANITOR_INTERVAL %q: %w", v, err)
		}
		if d < 0 || d > time.Hour {
			return fmt.Errorf("SEALBOX_JANITOR_INTERVAL %q: want 0s (disabled) to 1h", v)
		}
		bc.JanitorInterval = d
	}
	return nil
}

// loadSecretLimits reads the §9 secret-limit env vars and validates each one
// to [1, hard max] (0 is allowed for MaxFailedAttempts, which means "off").
func loadSecretLimits(getenv func(string) string, sc *SecretConfig) error {
	type limit struct {
		name string
		min  int
		max  int
		dst  *int
	}

	intLimits := []limit{
		{"SEALBOX_MAX_TEXT_BYTES", 1, 87377, &sc.MaxTextBytes},
		{"SEALBOX_DEFAULT_VIEWS", 1, store.MaxViews, &sc.DefaultViews},
		{"SEALBOX_MAX_VIEWS", 1, store.MaxViews, &sc.MaxViews},
	}

	for _, l := range intLimits {
		if v := getenv(l.name); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil {
				return fmt.Errorf("%s %q: not an integer", l.name, v)
			}
			if n < l.min || n > l.max {
				return fmt.Errorf("%s %q: want %d to %d", l.name, v, l.min, l.max)
			}
			*l.dst = n
		}
	}

	if v := getenv("SEALBOX_MAX_FAILED_ATTEMPTS"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			return fmt.Errorf("SEALBOX_MAX_FAILED_ATTEMPTS %q: not an integer", v)
		}
		if n < 0 || n > store.MaxFailedAttempts {
			return fmt.Errorf("SEALBOX_MAX_FAILED_ATTEMPTS %q: want 0 to %d", v, store.MaxFailedAttempts)
		}
		sc.MaxFailedAttempts = n
	}

	durLimits := []struct {
		name string
		min  time.Duration
		max  time.Duration
		dst  *time.Duration
	}{
		{"SEALBOX_DEFAULT_EXPIRY", time.Second, store.MaxExpiry, &sc.DefaultExpiry},
		{"SEALBOX_MAX_EXPIRY", time.Second, store.MaxExpiry, &sc.MaxExpiry},
	}

	for _, l := range durLimits {
		if v := getenv(l.name); v != "" {
			d, err := time.ParseDuration(v)
			if err != nil {
				return fmt.Errorf("%s %q: not a duration", l.name, v)
			}
			if d < l.min || d > l.max {
				return fmt.Errorf("%s %q: want %s to %s", l.name, v, l.min, l.max)
			}
			*l.dst = d
		}
	}
	int64Limits := []struct {
		name string
		min  int64
		max  int64
		dst  *int64
	}{
		{"SEALBOX_MAX_FILE_BYTES", 1, 1 << 30, &sc.MaxFileBytes},
		{"SEALBOX_MAX_UPLOAD_BYTES", 1, 2 << 30, &sc.MaxUploadBytes},
	}
	for _, l := range int64Limits {
		if v := getenv(l.name); v != "" {
			n, err := strconv.ParseInt(v, 10, 64)
			if err != nil {
				return fmt.Errorf("%s %q: not an integer", l.name, v)
			}
			if n < l.min || n > l.max {
				return fmt.Errorf("%s %q: want %d to %d", l.name, v, l.min, l.max)
			}
			*l.dst = n
		}
	}
	if v := getenv("SEALBOX_MAX_FILES"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			return fmt.Errorf("SEALBOX_MAX_FILES %q: not an integer", v)
		}
		if n < 1 || n > store.MaxFiles {
			return fmt.Errorf("SEALBOX_MAX_FILES %q: want 1 to %d", v, store.MaxFiles)
		}
		sc.MaxFiles = n
	}

	return nil
}

// validateSecretConfig enforces DEFAULT ≤ MAX for views and expiry so the
// user cannot misconfigure the system at startup.
func validateSecretConfig(sc SecretConfig) error {
	if sc.DefaultViews > sc.MaxViews {
		return fmt.Errorf("SEALBOX_DEFAULT_VIEWS (%d) must not exceed SEALBOX_MAX_VIEWS (%d)", sc.DefaultViews, sc.MaxViews)
	}
	if sc.DefaultExpiry > sc.MaxExpiry {
		return fmt.Errorf("SEALBOX_DEFAULT_EXPIRY (%s) must not exceed SEALBOX_MAX_EXPIRY (%s)", sc.DefaultExpiry, sc.MaxExpiry)
	}
	return nil
}

// loadRateLimits reads the §9 request limits.
func loadRateLimits(getenv func(string) string, rl *RateLimitConfig) error {
	limits := []struct {
		name     string
		min, max int
		dst      *int
	}{
		{"SEALBOX_CREATE_PER_IP", 1, 1000, &rl.CreatePerIP},
		{"SEALBOX_PENDING_PER_IP", 1, 100, &rl.PendingPerIP},
		{"SEALBOX_READ_PER_MINUTE", 1, 1000, &rl.ReadPerMinute},
		{"SEALBOX_FAILED_READS_PER_MINUTE", 1, 100, &rl.FailedReadsPerMinute},
		{"SEALBOX_META_PER_MINUTE", 1, 10000, &rl.MetaPerMinute},
		{"SEALBOX_RATELIMIT_MAX_KEYS", 1000, 10_000_000, &rl.MaxKeys},
	}
	for _, l := range limits {
		v := getenv(l.name)
		if v == "" {
			continue
		}
		n, err := strconv.Atoi(v)
		if err != nil || n < l.min || n > l.max {
			return fmt.Errorf("%s %q: want an integer from %d to %d", l.name, v, l.min, l.max)
		}
		*l.dst = n
	}
	for _, part := range strings.Split(getenv("SEALBOX_TRUSTED_PROXIES"), ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		p, err := netip.ParsePrefix(part)
		if err != nil {
			return fmt.Errorf("SEALBOX_TRUSTED_PROXIES %q: invalid CIDR: %w", part, err)
		}
		rl.TrustedProxies = append(rl.TrustedProxies, p.Masked())
	}
	return nil
}
