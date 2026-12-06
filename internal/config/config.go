// Package config loads sealbox settings from environment variables.
package config

import (
	"encoding/base64"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"os"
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
	// Dev allows the in-memory store without Valkey, from SEALBOX_DEV
	// (default false). The in-memory store loses data on restart, so it is a
	// development and test switch only.
	Dev bool
	// Secret holds the secret limits (§9). Always populated with defaults.
	Secret SecretConfig
	// Auth holds the optional "login to create" settings. AuthMode is "off"
	// unless SEALBOX_AUTH says otherwise.
	Auth AuthConfig
}

// Load builds a Config from getenv (os.Getenv in production), so tests never
// touch the real environment. A set but invalid value is an error: a typo
// must not silently fall back to a default.
func Load(getenv func(string) string) (Config, error) {
	cfg := Config{Addr: ":8080", MetricsAddr: ":9090", LogLevel: slog.LevelInfo, ShutdownDrain: 5 * time.Second}
	// §9 defaults: one view out of at most 100, 24 h out of at most 7 days.
	cfg.Secret = SecretConfig{MaxTextBytes: 65536, DefaultViews: 1, MaxViews: 100, DefaultExpiry: 24 * time.Hour, MaxExpiry: 7 * 24 * time.Hour, MaxFailedAttempts: 0}
	cfg.Auth = AuthConfig{AuthMode: "off", OIDCScopes: DefaultOIDCScopes, SessionTTL: DefaultSessionTTL, SessionIdle: SessionIdleTimeout}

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

	if err := loadSecretLimits(getenv, &cfg.Secret); err != nil {
		return Config{}, err
	}
	if err := validateSecretConfig(cfg.Secret); err != nil {
		return Config{}, err
	}
	if err := loadAuth(getenv, &cfg.Auth); err != nil {
		return Config{}, err
	}
	if err := validateAuthConfig(cfg.Auth); err != nil {
		return Config{}, err
	}
	return cfg, nil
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
func loadAuth(getenv func(string) string, ac *AuthConfig) error {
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
		if err != nil || u.Scheme != "https" || u.Host == "" {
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
		if err != nil || u.Scheme != "https" || u.Host == "" {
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
	}

	if len(ac.SessionKey) < 32 {
		return fmt.Errorf("SEALBOX_SESSION_KEY must be at least 32 bytes (base64)")
	}
	if ac.PublicURL == "" {
		return fmt.Errorf("SEALBOX_AUTH requires SEALBOX_PUBLIC_URL")
	}
	return nil
}
