// Package config loads sealbox settings from environment variables.
package config

import (
	"bytes"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/valkey-io/valkey-go"

	"github.com/crstian19/sealbox/internal/ratelimit"
	"github.com/crstian19/sealbox/internal/store"
)

// SecretConfig holds the secret limits from spec §9, loaded from env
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

// RequestConfig holds the request-a-secret settings (§4.3). The default TTL
// is fixed at 7 days; the instance caps what a client may ask for.
type RequestConfig struct {
	// DefaultTTL is the request lifetime when the client asks for none
	// (7 days, §4.3).
	DefaultTTL time.Duration
	// MaxTTL bounds the TTL a client may ask for (default 30 days, hard max
	// 30 days). SEALBOX_REQUEST_MAX_TTL.
	MaxTTL time.Duration
}

// DefaultRequestTTL is the request lifetime when the client asks for none
// (§4.3).
const DefaultRequestTTL = 7 * 24 * time.Hour

// AuditConfig holds the content-free audit log settings (spec §10). The log is
// off by default: an instance that does not ask for it records nothing.
type AuditConfig struct {
	// Mode is from SEALBOX_AUDIT: off, stdout or file (default off). "stdout"
	// writes JSON lines next to the request log, tagged "log":"audit".
	Mode string
	// File is the JSON-lines log path when Mode is "file", from
	// SEALBOX_AUDIT_FILE: an absolute path, created with mode 0600.
	File string
	// RecordIP includes the client IP in every audit event, from
	// SEALBOX_AUDIT_IP (default false). It is personal data: turning it on is
	// a decision the operator documents.
	RecordIP bool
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

// AuthConfig holds the optional "login to create" settings. Auth is off by
// default (AuthMode "off"); reading never requires login. Values are validated
// at startup so a misconfiguration fails fast, and no secret (client secret,
// session key) ever appears in an error or log.
type AuthConfig struct {
	// AuthMode is from SEALBOX_AUTH: off, oidc or github (default off).
	AuthMode string
	// OIDCIssuer is the OIDC issuer URL (https), from SEALBOX_OIDC_ISSUER.
	OIDCIssuer string
	// OIDCClientID is the OIDC client id, from SEALBOX_OIDC_CLIENT_ID.
	OIDCClientID string
	// OIDCClientSecret is the OIDC client secret, from
	// SEALBOX_OIDC_CLIENT_SECRET or SEALBOX_OIDC_CLIENT_SECRET_FILE.
	OIDCClientSecret string
	// OIDCScopes are the requested OIDC scopes (default "openid email profile"),
	// from SEALBOX_OIDC_SCOPES.
	OIDCScopes string
	// GitHubClientID is the GitHub OAuth app id, from SEALBOX_GITHUB_CLIENT_ID.
	GitHubClientID string
	// GitHubClientSecret is the GitHub OAuth app secret, from
	// SEALBOX_GITHUB_CLIENT_SECRET or SEALBOX_GITHUB_CLIENT_SECRET_FILE.
	GitHubClientSecret string
	// GitHubURL is the base URL of the GitHub web service (login, token
	// exchange), from SEALBOX_GITHUB_URL (default https://github.com).
	// Overridable only in dev (SEALBOX_DEV=true): an attacker-controlled
	// override in production would hand them the OAuth code.
	GitHubURL string
	// GitHubAPIURL is the base URL of the GitHub REST API (/user, /user/emails,
	// /user/memberships/orgs/{org}), from SEALBOX_GITHUB_API_URL (default
	// https://api.github.com). Same dev-only rule as GitHubURL.
	GitHubAPIURL string
	// GitHubOrgs is the comma-separated list of allowed GitHub orgs, from
	// SEALBOX_GITHUB_ORGS. Empty means "any GitHub user" only when
	// GitHubAllowAny is true; otherwise it is a startup error.
	GitHubOrgs string
	// GitHubAllowAny allows any GitHub user when GitHubOrgs is empty, from
	// SEALBOX_GITHUB_ALLOW_ANY (default false).
	GitHubAllowAny bool
	// AllowedDomains is the comma-separated list of allowed email domains
	// (exact match, no wildcards, lowercase), from SEALBOX_AUTH_ALLOWED_DOMAINS.
	AllowedDomains string
	// PublicURL is the https public URL of the instance, from SEALBOX_PUBLIC_URL.
	// Required when auth is on; used to build the redirect_uri.
	PublicURL string
	// SessionKey is the base64-encoded key (>= 32 bytes) that signs the session
	// cookie, from SEALBOX_SESSION_KEY or SEALBOX_SESSION_KEY_FILE.
	SessionKey []byte
	// SessionTTL is the absolute session lifetime (default 12h, max 7d), from
	// SEALBOX_SESSION_TTL.
	SessionTTL time.Duration
	// SessionIdle is the idle timeout after which a session expires (2h, fixed).
	SessionIdle time.Duration
}

// SessionIdleTimeout is the fixed idle timeout of a session: a session not
// used for this long expires even within its absolute lifetime.
const SessionIdleTimeout = 2 * time.Hour

// DefaultSessionTTL is the default absolute session lifetime.
const DefaultSessionTTL = 12 * time.Hour

// MaxSessionTTL is the maximum absolute session lifetime.
const MaxSessionTTL = 7 * 24 * time.Hour

// DefaultUploadBytesPerIPPerHour is the default per-client budget of declared
// padded upload bytes per hour (1 GiB, spec §9).
const DefaultUploadBytesPerIPPerHour int64 = 1 << 30

// MaxUploadBytesPerIPPerHour is the hard ceiling of the hourly upload budget
// (1 TiB, spec §9).
const MaxUploadBytesPerIPPerHour int64 = 1 << 40

// DefaultOIDCScopes is the default set of requested OIDC scopes.
const DefaultOIDCScopes = "openid email profile"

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
	// ValkeyAllowEviction runs anyway when Valkey's maxmemory-policy may drop
	// sealbox keys, from SEALBOX_VALKEY_ALLOW_EVICTION (default false). It
	// downgrades the startup failure to a warning; see the store section of
	// the spec.
	ValkeyAllowEviction bool
	// Dev allows the in-memory store without Valkey, from SEALBOX_DEV
	// (default false). The in-memory store loses data on restart, so it is a
	// development and test switch only.
	Dev bool
	// Secret holds the secret limits (§9). Always populated with defaults.
	Secret SecretConfig
	// Request holds the request-a-secret settings (§4.3). Always populated
	// with defaults.
	Request RequestConfig
	// Auth holds the optional "login to create" settings. AuthMode is "off"
	// unless SEALBOX_AUTH says otherwise.
	Auth AuthConfig
	// RateLimit holds the request limits (§9). Always populated with defaults.
	RateLimit RateLimitConfig
	// Networks holds the optional creation allow-list and rate-limit
	// exemption lists (§9). Empty lists mean "no restriction".
	Networks NetworksConfig
	// Blob holds the blob store settings (§6.2). Always populated with defaults.
	Blob BlobConfig
	// Audit holds the audit log settings (§10). Always populated with
	// defaults; Mode is "off" unless SEALBOX_AUDIT says otherwise.
	Audit AuditConfig
	// Brand holds the instance branding. Always populated with defaults.
	Brand BrandConfig
}

// brandLangs lists the interface languages the web UI ships, one per
// dictionary in web/src/lib/i18n. SEALBOX_DEFAULT_LANG accepts these codes.
var brandLangs = []string{"en", "es", "fr", "de", "pt"}

// BrandConfig holds the instance branding.
// A company brands its sealbox by configuration only; the sealbox mark in the
// footer stays visible always.
type BrandConfig struct {
	// Name is the instance name (1-40 chars, no control characters),
	// from SEALBOX_BRAND_NAME (default "sealbox").
	Name string
	// Logo is the brand logo content (png, webp or svg, at most 256 KiB),
	// read once at startup from the SEALBOX_BRAND_LOGO path. Empty means no
	// logo: the UI shows the default sealbox mark.
	Logo []byte
	// LogoType is the logo content type: image/png, image/webp or
	// image/svg+xml. Empty when Logo is empty.
	LogoType string
	// Favicon is the brand favicon content (png, webp or svg, at most 64 KiB),
	// read once at startup from the SEALBOX_BRAND_FAVICON path. Empty means
	// the embedded sealbox favicon.
	Favicon []byte
	// FaviconType is the favicon content type. Empty when Favicon is empty.
	FaviconType string
	// CSS is the mounted brand stylesheet content (at most 32 KiB), read once
	// at startup from the SEALBOX_BRAND_CSS path. It may override the --brand*
	// custom properties. Empty means no extra CSS.
	CSS []byte
	// DefaultLang is the instance default language: one of the language codes
	// the web UI ships (en, es, fr, de, pt; default "en"), from
	// SEALBOX_DEFAULT_LANG.
	DefaultLang string
	// ThemePicker shows the theme picker in the header (default true), from
	// SEALBOX_THEME_PICKER. False hides it and fixes the palette to the brand
	// seed, for an instance that wants its colour and nobody else's.
	ThemePicker bool
	// FooterLinks are the instance footer links (at most 5, https only;
	// http is allowed only with Dev), from SEALBOX_FOOTER_LINKS.
	FooterLinks []FooterLink
}

// FooterLink is one "Label|https://url" entry of SEALBOX_FOOTER_LINKS.
type FooterLink struct {
	Label string
	URL   string
}

// NetworksConfig holds the optional client-network rules (§9). An empty list
// means "no restriction".
type NetworksConfig struct {
	// CreateAllowed lists the networks allowed to create a secret or a
	// request, from SEALBOX_CREATE_ALLOWED_CIDRS. Empty (the default) allows
	// every client. Reading, responding and managing are never restricted.
	CreateAllowed []netip.Prefix
	// RateLimitExempt lists the networks that skip the per-IP creation and
	// read rate limits, from SEALBOX_RATELIMIT_EXEMPT_CIDRS. The failed-attempt
	// counters still apply: guessing stays bounded for everyone.
	RateLimitExempt []netip.Prefix
}

// RateLimitConfig holds the §9 request limits. Each value is validated
// against [1, hard max] at startup.
type RateLimitConfig struct {
	CreatePerIP               int            // SEALBOX_CREATE_PER_IP, per hour (default 30, max 1000)
	PendingPerIP              int            // SEALBOX_PENDING_PER_IP, concurrent (default 5, max 100)
	ReadPerMinute             int            // SEALBOX_READ_PER_MINUTE, per token and IP (default 10, max 1000)
	FailedReadsPerMinute      int            // SEALBOX_FAILED_READS_PER_MINUTE, per (id, IP) (default 5, max 100)
	FailedReadsPerIDPerMinute int            // SEALBOX_FAILED_READS_PER_ID_PER_MINUTE, per id (default 10× FailedReadsPerMinute, max 1000)
	MetaPerMinute             int            // SEALBOX_META_PER_MINUTE, per IP (default 60, max 10000)
	MaxKeys                   int            // SEALBOX_RATELIMIT_MAX_KEYS, in-memory cap (default 100000)
	TrustedProxies            []netip.Prefix // SEALBOX_TRUSTED_PROXIES, CIDRs allowed to set X-Forwarded-For
	// UploadBytesPerIPPerHour is the per-client budget of declared padded
	// upload bytes per hour, from SEALBOX_UPLOAD_BYTES_PER_IP_PER_HOUR
	// (default 1 GiB, 0 = off, hard max 1 TiB). A reservation whose declared
	// padded bytes do not fit is refused before anything is stored.
	UploadBytesPerIPPerHour int64
}

// Load builds a Config from getenv (os.Getenv in production), so tests never
// touch the real environment. A set but invalid value is an error: a typo
// must not silently fall back to a default.
func Load(getenv func(string) string) (Config, error) {
	cfg := Config{Addr: ":8080", MetricsAddr: ":9090", LogLevel: slog.LevelInfo, ShutdownDrain: 5 * time.Second}
	// §9 defaults: one view out of at most 100, 24 h out of at most 7 days.
	cfg.Secret = SecretConfig{MaxTextBytes: 65536, DefaultViews: 1, MaxViews: 100, DefaultExpiry: 24 * time.Hour, MaxExpiry: 7 * 24 * time.Hour, MaxFailedAttempts: 0, MaxFileBytes: 100 << 20, MaxUploadBytes: 128 << 20, MaxFiles: 10}
	cfg.Auth = AuthConfig{AuthMode: "off", OIDCScopes: DefaultOIDCScopes, SessionTTL: DefaultSessionTTL, SessionIdle: SessionIdleTimeout, GitHubURL: "https://github.com", GitHubAPIURL: "https://api.github.com"}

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
		// The parser's error quotes the URL, password included, and main logs
		// whatever Load returns, so the cause is dropped on purpose: even the
		// inner error can quote a fragment of the password.
		if _, err := valkey.ParseURL(v); err != nil {
			return Config{}, errors.New("SEALBOX_VALKEY_URL is invalid: want " +
				"redis[s]://[user:password@]host:port[/db], valkey[s]://… or unix://path")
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

	if v := getenv("SEALBOX_VALKEY_ALLOW_EVICTION"); v != "" {
		switch strings.ToLower(v) {
		case "1", "true", "yes", "on":
			cfg.ValkeyAllowEviction = true
		case "0", "false", "no", "off":
			cfg.ValkeyAllowEviction = false
		default:
			return Config{}, fmt.Errorf("SEALBOX_VALKEY_ALLOW_EVICTION %q: want a boolean", v)
		}
	}

	if cfg.ValkeyURL == "" && !cfg.Dev {
		return Config{}, fmt.Errorf("set SEALBOX_VALKEY_URL, or SEALBOX_DEV=true for the in-memory store")
	}

	// Brand defaults are always present; a set but invalid value fails the
	// startup, like every other setting.
	cfg.Brand = BrandConfig{Name: "sealbox", DefaultLang: "en", ThemePicker: true}
	if err := loadBrand(getenv, &cfg.Brand, cfg.Dev); err != nil {
		return Config{}, err
	}

	cfg.RateLimit = RateLimitConfig{CreatePerIP: 30, PendingPerIP: 5, ReadPerMinute: 10, FailedReadsPerMinute: 5, MetaPerMinute: 60, MaxKeys: 100_000, UploadBytesPerIPPerHour: DefaultUploadBytesPerIPPerHour}
	if err := loadRateLimits(getenv, &cfg.RateLimit); err != nil {
		return Config{}, err
	}
	if err := loadNetworks(getenv, &cfg.Networks); err != nil {
		return Config{}, err
	}
	if err := loadSecretLimits(getenv, &cfg.Secret); err != nil {
		return Config{}, err
	}
	if err := validateSecretConfig(cfg.Secret); err != nil {
		return Config{}, err
	}
	cfg.Request = RequestConfig{DefaultTTL: DefaultRequestTTL, MaxTTL: store.MaxExpiry}
	if err := loadRequestConfig(getenv, &cfg.Request); err != nil {
		return Config{}, err
	}
	if err := loadAuth(getenv, &cfg.Auth, cfg.Dev); err != nil {
		return Config{}, err
	}
	if err := validateAuthConfig(cfg.Auth); err != nil {
		return Config{}, err
	}
	if err := loadBlobConfig(getenv, &cfg.Blob); err != nil {
		return Config{}, err
	}
	if err := loadAuditConfig(getenv, &cfg.Audit); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// loadAuditConfig reads the audit log env vars (spec §10) and validates them:
// SEALBOX_AUDIT is off, stdout or file (default off); the file mode needs an
// absolute SEALBOX_AUDIT_FILE that can be created with mode 0600, and setting
// the path without the file mode is an error so a typo never silently drops
// the records. SEALBOX_AUDIT_IP is a boolean.
func loadAuditConfig(getenv func(string) string, ac *AuditConfig) error {
	ac.Mode = "off"
	if v := getenv("SEALBOX_AUDIT"); v != "" {
		switch mode := strings.ToLower(v); mode {
		case "off", "stdout", "file":
			ac.Mode = mode
		default:
			return fmt.Errorf("SEALBOX_AUDIT %q: want off, stdout or file", v)
		}
	}

	if v := getenv("SEALBOX_AUDIT_FILE"); v != "" {
		if ac.Mode != "file" {
			return fmt.Errorf("SEALBOX_AUDIT_FILE is set but SEALBOX_AUDIT is %q: want file", ac.Mode)
		}
		if !filepath.IsAbs(v) {
			return fmt.Errorf("SEALBOX_AUDIT_FILE %q: must be an absolute path", v)
		}
		// Open the log the same way the sink will, so a path the process
		// cannot write fails at startup instead of on the first event.
		f, err := os.OpenFile(v, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600) //nolint:gosec // G304: the path is operator configuration (SEALBOX_AUDIT_FILE), opened once at startup.
		if err != nil {
			return fmt.Errorf("SEALBOX_AUDIT_FILE %q: %w", v, err)
		}
		if err := f.Close(); err != nil {
			return fmt.Errorf("SEALBOX_AUDIT_FILE %q: %w", v, err)
		}
		ac.File = v
	}
	if ac.Mode == "file" && ac.File == "" {
		return fmt.Errorf("SEALBOX_AUDIT=file requires SEALBOX_AUDIT_FILE")
	}

	if v := getenv("SEALBOX_AUDIT_IP"); v != "" {
		switch strings.ToLower(v) {
		case "1", "true", "yes", "on":
			ac.RecordIP = true
		case "0", "false", "no", "off":
			ac.RecordIP = false
		default:
			return fmt.Errorf("SEALBOX_AUDIT_IP %q: want a boolean", v)
		}
	}
	return nil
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

// loadRequestConfig reads the request-a-secret env vars (§4.3).
// SEALBOX_REQUEST_MAX_TTL is a Go duration in [1s, 30d] and may not be below
// the fixed 7-day default request TTL.
func loadRequestConfig(getenv func(string) string, rc *RequestConfig) error {
	if v := getenv("SEALBOX_REQUEST_MAX_TTL"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil {
			return fmt.Errorf("SEALBOX_REQUEST_MAX_TTL %q: not a duration", v)
		}
		if d < time.Second || d > store.MaxExpiry {
			return fmt.Errorf("SEALBOX_REQUEST_MAX_TTL %q: want %s to %s", v, time.Second, store.MaxExpiry)
		}
		rc.MaxTTL = d
	}
	if rc.MaxTTL < rc.DefaultTTL {
		return fmt.Errorf("SEALBOX_REQUEST_MAX_TTL (%s) must not be below the default request TTL (%s)", rc.MaxTTL, rc.DefaultTTL)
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

// loadAuth reads the login-to-create env vars into ac and validates them.
// Secret values (client secrets, session key) never appear in errors; when a
// _FILE variant is set it wins over the inline value and the file content is
// read here so the caller only ever sees the config struct.
func loadAuth(getenv func(string) string, ac *AuthConfig, dev bool) error {
	if v := getenv("SEALBOX_AUTH"); v != "" {
		switch strings.ToLower(v) {
		case "off", "oidc", "github":
			ac.AuthMode = strings.ToLower(v)
		default:
			return fmt.Errorf("SEALBOX_AUTH %q: want off, oidc or github", v)
		}
	}

	if v := getenv("SEALBOX_OIDC_ISSUER"); v != "" {
		u, err := url.Parse(v)
		if err != nil || u.Host == "" || (u.Scheme != "https" && (!dev || u.Scheme != "http")) {
			return fmt.Errorf("SEALBOX_OIDC_ISSUER must be an https URL")
		}
		ac.OIDCIssuer = v
	}
	if v := getenv("SEALBOX_OIDC_CLIENT_ID"); v != "" {
		ac.OIDCClientID = v
	}
	if v, err := readSecret(getenv, "SEALBOX_OIDC_CLIENT_SECRET", "SEALBOX_OIDC_CLIENT_SECRET_FILE"); err != nil {
		return err
	} else if v != "" {
		ac.OIDCClientSecret = v
	}
	if v := getenv("SEALBOX_OIDC_SCOPES"); v != "" {
		ac.OIDCScopes = v
	}

	if v := getenv("SEALBOX_GITHUB_CLIENT_ID"); v != "" {
		ac.GitHubClientID = v
	}
	if v, err := readSecret(getenv, "SEALBOX_GITHUB_CLIENT_SECRET", "SEALBOX_GITHUB_CLIENT_SECRET_FILE"); err != nil {
		return err
	} else if v != "" {
		ac.GitHubClientSecret = v
	}
	if v := getenv("SEALBOX_GITHUB_ORGS"); v != "" {
		ac.GitHubOrgs = v
	}
	if err := loadGitHubBaseURL(getenv, "SEALBOX_GITHUB_URL", &ac.GitHubURL, dev); err != nil {
		return err
	}
	if err := loadGitHubBaseURL(getenv, "SEALBOX_GITHUB_API_URL", &ac.GitHubAPIURL, dev); err != nil {
		return err
	}
	if v := getenv("SEALBOX_GITHUB_ALLOW_ANY"); v != "" {
		switch strings.ToLower(v) {
		case "1", "true", "yes", "on":
			ac.GitHubAllowAny = true
		case "0", "false", "no", "off":
			ac.GitHubAllowAny = false
		default:
			return fmt.Errorf("SEALBOX_GITHUB_ALLOW_ANY %q: want a boolean", v)
		}
	}

	if v := getenv("SEALBOX_AUTH_ALLOWED_DOMAINS"); v != "" {
		ac.AllowedDomains = strings.ToLower(v)
	}

	if v := getenv("SEALBOX_PUBLIC_URL"); v != "" {
		u, err := url.Parse(v)
		if err != nil || u.Host == "" || (u.Scheme != "https" && (!dev || u.Scheme != "http")) {
			return fmt.Errorf("SEALBOX_PUBLIC_URL must be an https URL")
		}
		ac.PublicURL = v
	}

	if v, err := readSecret(getenv, "SEALBOX_SESSION_KEY", "SEALBOX_SESSION_KEY_FILE"); err != nil {
		return err
	} else if v != "" {
		key, err := base64.StdEncoding.DecodeString(v)
		if err != nil {
			return fmt.Errorf("SEALBOX_SESSION_KEY must be base64")
		}
		ac.SessionKey = key
	}

	if v := getenv("SEALBOX_SESSION_TTL"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil {
			return fmt.Errorf("SEALBOX_SESSION_TTL %q: not a duration", v)
		}
		if d <= 0 || d > MaxSessionTTL {
			return fmt.Errorf("SEALBOX_SESSION_TTL %q: want 0s to %s", v, MaxSessionTTL)
		}
		ac.SessionTTL = d
	}

	return nil
}

// readSecret reads a secret from either its inline env var or its _FILE
// variant (the file wins). The value is trimmed of surrounding whitespace and
// a trailing newline; it never appears in any error text.
func readSecret(getenv func(string) string, inline, fileVar string) (string, error) {
	if fv := getenv(fileVar); fv != "" {
		b, err := os.ReadFile(fv) //nolint:gosec
		if err != nil {
			return "", fmt.Errorf("%s: cannot read file", fileVar)
		}
		return strings.TrimSpace(string(b)), nil
	}
	return strings.TrimSpace(getenv(inline)), nil
}

// loadGitHubBaseURL reads and validates one GitHub base URL (SEALBOX_GITHUB_URL
// or SEALBOX_GITHUB_API_URL). Outside dev, setting either one is an error: an
// attacker-controlled override would hand them the OAuth code. Like
// SEALBOX_OIDC_ISSUER, the URL must be valid, absolute and https (http is
// allowed only in dev so the e2e fake provider works); the default is kept
// when the var is unset.
func loadGitHubBaseURL(getenv func(string) string, name string, dst *string, dev bool) error {
	v := getenv(name)
	if v == "" {
		return nil
	}
	if !dev {
		return fmt.Errorf("%s: only allowed with SEALBOX_DEV=true", name)
	}
	u, err := url.Parse(v)
	if err != nil || u.Host == "" || (u.Scheme != "https" && (!dev || u.Scheme != "http")) {
		return fmt.Errorf("%s must be an https URL", name)
	}
	// The handlers append paths that start with "/".
	*dst = strings.TrimRight(v, "/")
	return nil
}

// validateAuthConfig enforces the cross-field rules of the auth settings:
// every mode needs its provider credentials, the session key and the public
// URL, and GitHub needs either an org list or the explicit allow-any switch.
func validateAuthConfig(ac AuthConfig) error {
	if ac.AuthMode == "off" {
		return nil
	}

	switch ac.AuthMode {
	case "oidc":
		if ac.OIDCIssuer == "" {
			return fmt.Errorf("SEALBOX_AUTH=oidc requires SEALBOX_OIDC_ISSUER")
		}
		if ac.OIDCClientID == "" {
			return fmt.Errorf("SEALBOX_AUTH=oidc requires SEALBOX_OIDC_CLIENT_ID")
		}
		if ac.OIDCClientSecret == "" {
			return fmt.Errorf("SEALBOX_AUTH=oidc requires SEALBOX_OIDC_CLIENT_SECRET (or _FILE)")
		}
	case "github":
		if ac.GitHubClientID == "" {
			return fmt.Errorf("SEALBOX_AUTH=github requires SEALBOX_GITHUB_CLIENT_ID")
		}
		if ac.GitHubClientSecret == "" {
			return fmt.Errorf("SEALBOX_AUTH=github requires SEALBOX_GITHUB_CLIENT_SECRET (or _FILE)")
		}
		if ac.GitHubOrgs == "" && !ac.GitHubAllowAny {
			return fmt.Errorf("SEALBOX_AUTH=github requires SEALBOX_GITHUB_ORGS or SEALBOX_GITHUB_ALLOW_ANY=true")
		}
		if ac.GitHubURL == "" || ac.GitHubAPIURL == "" {
			return fmt.Errorf("SEALBOX_AUTH=github requires both base URLs")
		}
	}

	if len(ac.SessionKey) < 32 {
		return fmt.Errorf("SEALBOX_SESSION_KEY must be at least 32 bytes (base64)")
	}
	if ac.PublicURL == "" {
		return fmt.Errorf("SEALBOX_AUTH requires SEALBOX_PUBLIC_URL")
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
		{"SEALBOX_FAILED_READS_PER_ID_PER_MINUTE", 1, 1000, &rl.FailedReadsPerIDPerMinute},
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
	trusted, err := ratelimit.ParsePrefixes(getenv("SEALBOX_TRUSTED_PROXIES"))
	if err != nil {
		return fmt.Errorf("SEALBOX_TRUSTED_PROXIES: %w", err)
	}
	rl.TrustedProxies = trusted

	// The upload quota is a byte budget, not a request count: 0 turns it off,
	// and any other value is bounded so a typo cannot hand out an unlimited
	// budget.
	if v := getenv("SEALBOX_UPLOAD_BYTES_PER_IP_PER_HOUR"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 0 || n > MaxUploadBytesPerIPPerHour {
			return fmt.Errorf("SEALBOX_UPLOAD_BYTES_PER_IP_PER_HOUR %q: want an integer from 0 to %d", v, MaxUploadBytesPerIPPerHour)
		}
		rl.UploadBytesPerIPPerHour = n
	}

	// The per-id failed-read ceiling defaults to 10× the per-(id, IP) limit, so
	// one client's wrong guesses fill their own bucket long before a distributed
	// guesser trips the id-wide ceiling (§9).
	if rl.FailedReadsPerIDPerMinute == 0 {
		rl.FailedReadsPerIDPerMinute = 10 * rl.FailedReadsPerMinute
	}
	if rl.FailedReadsPerIDPerMinute <= rl.FailedReadsPerMinute {
		return fmt.Errorf("SEALBOX_FAILED_READS_PER_ID_PER_MINUTE must be above SEALBOX_FAILED_READS_PER_MINUTE so one client cannot lock out the recipient")
	}
	return nil
}

// loadNetworks reads the optional client-network rules (§9):
// SEALBOX_CREATE_ALLOWED_CIDRS and SEALBOX_RATELIMIT_EXEMPT_CIDRS. Both are
// comma-separated CIDR lists that also accept bare addresses as /32 or /128,
// parsed exactly like SEALBOX_TRUSTED_PROXIES; an invalid entry is a startup
// error so a typo never silently opens or narrows a rule. Empty disables the
// rule.
func loadNetworks(getenv func(string) string, nc *NetworksConfig) error {
	allowed, err := ratelimit.ParsePrefixes(getenv("SEALBOX_CREATE_ALLOWED_CIDRS"))
	if err != nil {
		return fmt.Errorf("SEALBOX_CREATE_ALLOWED_CIDRS: %w", err)
	}
	nc.CreateAllowed = allowed

	exempt, err := ratelimit.ParsePrefixes(getenv("SEALBOX_RATELIMIT_EXEMPT_CIDRS"))
	if err != nil {
		return fmt.Errorf("SEALBOX_RATELIMIT_EXEMPT_CIDRS: %w", err)
	}
	nc.RateLimitExempt = exempt
	return nil
}

// loadBrand reads the instance branding settings and validates them. A set
// but invalid value fails the startup with a clear error. The brand files are
// read once here and kept in memory, so a later disk change never affects a
// running instance and the content type never comes from the file name.
func loadBrand(getenv func(string) string, b *BrandConfig, dev bool) error {
	if v := getenv("SEALBOX_BRAND_NAME"); v != "" {
		if err := validateBrandName(v); err != nil {
			return err
		}
		b.Name = v
	}

	if v := getenv("SEALBOX_DEFAULT_LANG"); v != "" {
		if !slices.Contains(brandLangs, v) {
			return fmt.Errorf("SEALBOX_DEFAULT_LANG %q: want one of %s", v, strings.Join(brandLangs, ", "))
		}
		b.DefaultLang = v
	}

	if v := getenv("SEALBOX_THEME_PICKER"); v != "" {
		switch strings.ToLower(v) {
		case "1", "true", "yes", "on":
			b.ThemePicker = true
		case "0", "false", "no", "off":
			b.ThemePicker = false
		default:
			return fmt.Errorf("SEALBOX_THEME_PICKER %q: want a boolean", v)
		}
	}

	if v := getenv("SEALBOX_BRAND_LOGO"); v != "" {
		logo, err := readBrandImage(v, 256*1024)
		if err != nil {
			return err
		}
		b.Logo, b.LogoType = logo.content, logo.contentType
	}

	if v := getenv("SEALBOX_BRAND_FAVICON"); v != "" {
		icon, err := readBrandImage(v, 64*1024)
		if err != nil {
			return err
		}
		b.Favicon, b.FaviconType = icon.content, icon.contentType
	}

	if v := getenv("SEALBOX_BRAND_CSS"); v != "" {
		//nolint:gosec // G304: the path is operator configuration (SEALBOX_BRAND_CSS), read once at startup.
		css, err := os.ReadFile(v)
		if err != nil {
			return fmt.Errorf("SEALBOX_BRAND_CSS: %w", err)
		}
		if len(css) > 32*1024 {
			return fmt.Errorf("SEALBOX_BRAND_CSS %s: at most 32 KiB", v)
		}
		b.CSS = css
	}

	if v := getenv("SEALBOX_FOOTER_LINKS"); v != "" {
		links, err := parseFooterLinks(v, dev)
		if err != nil {
			return err
		}
		b.FooterLinks = links
	}
	return nil
}

// validateBrandName enforces the SEALBOX_BRAND_NAME rules: 1-40 characters
// with no control characters and no leading or trailing whitespace. The name
// is rendered as text, never as HTML, so this is about presentation only.
func validateBrandName(name string) error {
	if utf8.RuneCountInString(name) < 1 || utf8.RuneCountInString(name) > 40 {
		return fmt.Errorf("SEALBOX_BRAND_NAME: want 1 to 40 characters")
	}
	if strings.TrimSpace(name) != name {
		return fmt.Errorf("SEALBOX_BRAND_NAME: no leading or trailing whitespace")
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return fmt.Errorf("SEALBOX_BRAND_NAME: no control characters")
		}
	}
	return nil
}

// brandImage is a brand image file read once at startup.
type brandImage struct {
	contentType string
	content     []byte
}

// readBrandImage reads one brand image, checks its size and type by content
// (never by file name extension: a PNG renamed .svg must be rejected) and
// returns its content and content type. The image types are png, webp and svg;
// svg must parse as XML with an <svg> root element.
func readBrandImage(path string, maxSize int) (brandImage, error) {
	//nolint:gosec // G304: the path is operator configuration (SEALBOX_BRAND_*, read once at startup).
	data, err := os.ReadFile(path)
	if err != nil {
		return brandImage{}, fmt.Errorf("SEALBOX brand file: %w", err)
	}
	if len(data) > maxSize {
		return brandImage{}, fmt.Errorf("SEALBOX brand file %s: at most %d KiB", path, maxSize/1024)
	}

	switch {
	case bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")):
		return brandImage{contentType: "image/png", content: data}, nil
	case bytes.HasPrefix(data, []byte("RIFF")) && bytes.HasPrefix(data[8:min(len(data), 12)], []byte("WEBP")):
		return brandImage{contentType: "image/webp", content: data}, nil
	case bytes.Contains(data[:min(len(data), 1024)], []byte("<svg")):
		// SVG is text: parse it as XML so a PNG renamed .svg, or any other
		// file that merely contains "<svg", fails at startup.
		var probe struct {
			XMLName xml.Name
		}
		if err := xml.Unmarshal(data, &probe); err != nil {
			return brandImage{}, fmt.Errorf("SEALBOX brand file %s: svg must be valid XML: %w", path, err)
		}
		if probe.XMLName.Local != "svg" {
			return brandImage{}, fmt.Errorf("SEALBOX brand file %s: svg root element must be <svg>", path)
		}
		return brandImage{contentType: "image/svg+xml", content: data}, nil
	default:
		return brandImage{}, fmt.Errorf("SEALBOX brand file %s: want png, webp or svg", path)
	}
}

// parseFooterLinks parses SEALBOX_FOOTER_LINKS ("Label|https://url,...", at
// most 5 links). URLs must be https; http is accepted only in dev mode so a
// local instance can link to a plaintext endpoint. Labels are at most 40
// characters and rendered as text, so control characters and pipes are
// rejected.
func parseFooterLinks(v string, dev bool) ([]FooterLink, error) {
	parts := strings.Split(v, ",")
	if len(parts) > 5 {
		return nil, fmt.Errorf("SEALBOX_FOOTER_LINKS: at most 5 links")
	}
	var links []FooterLink
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		label, rawURL, found := strings.Cut(part, "|")
		if !found {
			return nil, fmt.Errorf("SEALBOX_FOOTER_LINKS %q: want Label|https://url", part)
		}
		label = strings.TrimSpace(label)
		rawURL = strings.TrimSpace(rawURL)
		if label == "" {
			return nil, fmt.Errorf("SEALBOX_FOOTER_LINKS %q: empty label", part)
		}
		if utf8.RuneCountInString(label) > 40 {
			return nil, fmt.Errorf("SEALBOX_FOOTER_LINKS %q: label at most 40 characters", part)
		}
		for _, r := range label {
			if unicode.IsControl(r) {
				return nil, fmt.Errorf("SEALBOX_FOOTER_LINKS %q: label has control characters", part)
			}
		}
		u, err := url.Parse(rawURL)
		if err != nil {
			return nil, fmt.Errorf("SEALBOX_FOOTER_LINKS %q: invalid URL: %w", part, err)
		}
		if u.Host == "" || (u.Scheme != "https" && (!dev || u.Scheme != "http")) {
			return nil, fmt.Errorf("SEALBOX_FOOTER_LINKS %q: want an absolute https URL", part)
		}
		links = append(links, FooterLink{Label: label, URL: rawURL})
	}
	if len(links) == 0 && strings.TrimSpace(v) != "" {
		return nil, fmt.Errorf("SEALBOX_FOOTER_LINKS: no valid links")
	}
	return links, nil
}
