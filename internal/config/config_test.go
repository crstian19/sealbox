package config

import (
	"bytes"
	"encoding/base64"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
)

func env(pairs map[string]string) func(string) string {
	return func(k string) string { return pairs[k] }
}

// secretDefaults is the SecretConfig that Load populates when no secret-limit
// env vars are set.
var secretDefaults = SecretConfig{
	MaxTextBytes:      65536,
	DefaultViews:      1,
	MaxViews:          100,
	DefaultExpiry:     24 * time.Hour,
	MaxExpiry:         7 * 24 * time.Hour,
	MaxFailedAttempts: 0,
}

// authDefaults is the AuthConfig that Load populates when no auth env vars
// are set.
var authDefaults = AuthConfig{
	AuthMode:    "off",
	OIDCScopes:  DefaultOIDCScopes,
	SessionTTL:  DefaultSessionTTL,
	SessionIdle: SessionIdleTimeout,
}

func TestLoad(t *testing.T) {
	tests := []struct {
		name    string
		env     map[string]string
		want    Config
		wantErr bool
	}{
		{
			name: "defaults",
			env:  map[string]string{"SEALBOX_DEV": "true"},
			want: Config{Addr: ":8080", MetricsAddr: ":9090", LogLevel: slog.LevelInfo, ShutdownDrain: 5 * time.Second, Dev: true, Secret: secretDefaults, Auth: authDefaults},
		},
		{
			name: "custom addr",
			env:  map[string]string{"SEALBOX_DEV": "true", "SEALBOX_ADDR": ":9000"},
			want: Config{Addr: ":9000", MetricsAddr: ":9090", LogLevel: slog.LevelInfo, ShutdownDrain: 5 * time.Second, Dev: true, Secret: secretDefaults, Auth: authDefaults},
		},
		{
			name: "custom metrics addr",
			env:  map[string]string{"SEALBOX_DEV": "true", "SEALBOX_METRICS_ADDR": "127.0.0.1:9100"},
			want: Config{Addr: ":8080", MetricsAddr: "127.0.0.1:9100", LogLevel: slog.LevelInfo, ShutdownDrain: 5 * time.Second, Dev: true, Secret: secretDefaults, Auth: authDefaults},
		},
		{
			name:    "metrics addr equal to app addr is invalid",
			env:     map[string]string{"SEALBOX_DEV": "true", "SEALBOX_ADDR": ":9090"},
			wantErr: true,
		},
		{
			name: "drain as a duration",
			env:  map[string]string{"SEALBOX_DEV": "true", "SEALBOX_SHUTDOWN_DRAIN": "250ms"},
			want: Config{Addr: ":8080", MetricsAddr: ":9090", LogLevel: slog.LevelInfo, ShutdownDrain: 250 * time.Millisecond, Dev: true, Secret: secretDefaults, Auth: authDefaults},
		},
		{
			name: "zero drain",
			env:  map[string]string{"SEALBOX_DEV": "true", "SEALBOX_SHUTDOWN_DRAIN": "0s"},
			want: Config{Addr: ":8080", MetricsAddr: ":9090", LogLevel: slog.LevelInfo, ShutdownDrain: 0, Dev: true, Secret: secretDefaults, Auth: authDefaults},
		},
		{
			name:    "drain without unit is invalid",
			env:     map[string]string{"SEALBOX_DEV": "true", "SEALBOX_SHUTDOWN_DRAIN": "100"},
			wantErr: true,
		},
		{
			name:    "negative drain is invalid",
			env:     map[string]string{"SEALBOX_DEV": "true", "SEALBOX_SHUTDOWN_DRAIN": "-1s"},
			wantErr: true,
		},
		{
			name:    "drain over a minute is invalid",
			env:     map[string]string{"SEALBOX_DEV": "true", "SEALBOX_SHUTDOWN_DRAIN": "2m"},
			wantErr: true,
		},
		{
			name: "both on port 0 is allowed",
			env:  map[string]string{"SEALBOX_DEV": "true", "SEALBOX_ADDR": "127.0.0.1:0", "SEALBOX_METRICS_ADDR": "127.0.0.1:0"},
			want: Config{Addr: "127.0.0.1:0", MetricsAddr: "127.0.0.1:0", LogLevel: slog.LevelInfo, ShutdownDrain: 5 * time.Second, Dev: true, Secret: secretDefaults, Auth: authDefaults},
		},
		{
			name:    "metrics addr without port is invalid",
			env:     map[string]string{"SEALBOX_DEV": "true", "SEALBOX_METRICS_ADDR": "localhost"},
			wantErr: true,
		},
		{
			name: "host port addr",
			env:  map[string]string{"SEALBOX_DEV": "true", "SEALBOX_ADDR": "127.0.0.1:8080"},
			want: Config{Addr: "127.0.0.1:8080", MetricsAddr: ":9090", LogLevel: slog.LevelInfo, ShutdownDrain: 5 * time.Second, Dev: true, Secret: secretDefaults, Auth: authDefaults},
		},
		{
			name:    "addr without port is invalid",
			env:     map[string]string{"SEALBOX_DEV": "true", "SEALBOX_ADDR": "localhost"},
			wantErr: true,
		},
		{
			name:    "addr with two ports is invalid",
			env:     map[string]string{"SEALBOX_DEV": "true", "SEALBOX_ADDR": ":8080:9090"},
			wantErr: true,
		},
		{
			name: "debug log level",
			env:  map[string]string{"SEALBOX_DEV": "true", "SEALBOX_LOG_LEVEL": "debug"},
			want: Config{Addr: ":8080", MetricsAddr: ":9090", LogLevel: slog.LevelDebug, ShutdownDrain: 5 * time.Second, Dev: true, Secret: secretDefaults, Auth: authDefaults},
		},
		{
			name: "warn log level",
			env:  map[string]string{"SEALBOX_DEV": "true", "SEALBOX_LOG_LEVEL": "warn"},
			want: Config{Addr: ":8080", MetricsAddr: ":9090", LogLevel: slog.LevelWarn, ShutdownDrain: 5 * time.Second, Dev: true, Secret: secretDefaults, Auth: authDefaults},
		},
		{
			name: "log level is case insensitive",
			env:  map[string]string{"SEALBOX_DEV": "true", "SEALBOX_LOG_LEVEL": "ERROR"},
			want: Config{Addr: ":8080", MetricsAddr: ":9090", LogLevel: slog.LevelError, ShutdownDrain: 5 * time.Second, Dev: true, Secret: secretDefaults, Auth: authDefaults},
		},
		{
			name:    "unknown log level is an error",
			env:     map[string]string{"SEALBOX_DEV": "true", "SEALBOX_LOG_LEVEL": "loud"},
			wantErr: true,
		},
		{
			name: "empty log level falls back to info",
			env:  map[string]string{"SEALBOX_DEV": "true", "SEALBOX_LOG_LEVEL": ""},
			want: Config{Addr: ":8080", MetricsAddr: ":9090", LogLevel: slog.LevelInfo, ShutdownDrain: 5 * time.Second, Dev: true, Secret: secretDefaults, Auth: authDefaults},
		},
		{
			name:    "no Valkey URL and no DEV is invalid",
			env:     map[string]string{},
			wantErr: true,
		},
		{
			name: "Valkey URL without DEV is valid",
			env:  map[string]string{"SEALBOX_VALKEY_URL": "redis://localhost:6379/0"},
			want: Config{Addr: ":8080", MetricsAddr: ":9090", LogLevel: slog.LevelInfo, ShutdownDrain: 5 * time.Second, ValkeyURL: "redis://localhost:6379/0", Secret: secretDefaults, Auth: authDefaults},
		},
		{
			name:    "Valkey URL with a bad scheme is invalid",
			env:     map[string]string{"SEALBOX_VALKEY_URL": "http://localhost:6379/0"},
			wantErr: true,
		},
		{
			name:    "Valkey URL with a bad database number is invalid",
			env:     map[string]string{"SEALBOX_VALKEY_URL": "redis://localhost:6379/abc"},
			wantErr: true,
		},
		{
			name: "Valkey URL with credentials is valid",
			env:  map[string]string{"SEALBOX_VALKEY_URL": "redis://user:secretpass@valkey:6379/2"},                                                                                                                      //nolint:gosec // test fixture, not a real credential
			want: Config{Addr: ":8080", MetricsAddr: ":9090", LogLevel: slog.LevelInfo, ShutdownDrain: 5 * time.Second, ValkeyURL: "redis://user:secretpass@valkey:6379/2", Secret: secretDefaults, Auth: authDefaults}, //nolint:gosec // test fixture, not a real credential
		},
		{
			name: "SEALBOX_DEV is case-insensitive true",
			env:  map[string]string{"SEALBOX_DEV": "TRUE"},
			want: Config{Addr: ":8080", MetricsAddr: ":9090", LogLevel: slog.LevelInfo, ShutdownDrain: 5 * time.Second, Dev: true, Secret: secretDefaults, Auth: authDefaults},
		},
		{
			name: "SEALBOX_DEV false is valid",
			env:  map[string]string{"SEALBOX_DEV": "false", "SEALBOX_VALKEY_URL": "redis://localhost:6379/0"},
			want: Config{Addr: ":8080", MetricsAddr: ":9090", LogLevel: slog.LevelInfo, ShutdownDrain: 5 * time.Second, ValkeyURL: "redis://localhost:6379/0", Secret: secretDefaults, Auth: authDefaults},
		},
		{
			name:    "SEALBOX_DEV invalid value is invalid",
			env:     map[string]string{"SEALBOX_DEV": "maybe"},
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Load(env(tt.env))
			if (err != nil) != tt.wantErr {
				t.Fatalf("Load() error = %v, wantErr %v", err, tt.wantErr)
			}
			if err != nil {
				return
			}
			if diff := cmp.Diff(got, tt.want); diff != "" {
				t.Errorf("Load() diff (-got +want):\n%s", diff)
			}
		})
	}
}

func TestLoadSecretLimits(t *testing.T) {
	tests := []struct {
		name    string
		env     map[string]string
		want    SecretConfig
		wantErr bool
	}{
		{
			name: "defaults",
			env:  map[string]string{"SEALBOX_DEV": "true"},
			want: secretDefaults,
		},
		{
			name: "custom max text bytes",
			env:  map[string]string{"SEALBOX_DEV": "true", "SEALBOX_MAX_TEXT_BYTES": "32768"},
			want: SecretConfig{MaxTextBytes: 32768, DefaultViews: 1, MaxViews: 100, DefaultExpiry: 24 * time.Hour, MaxExpiry: 7 * 24 * time.Hour, MaxFailedAttempts: 0},
		},
		{
			name:    "max text bytes zero is invalid",
			env:     map[string]string{"SEALBOX_DEV": "true", "SEALBOX_MAX_TEXT_BYTES": "0"},
			wantErr: true,
		},
		{
			name:    "max text bytes over hard max is invalid",
			env:     map[string]string{"SEALBOX_DEV": "true", "SEALBOX_MAX_TEXT_BYTES": "2097153"},
			wantErr: true,
		},
		{
			name:    "max text bytes not integer is invalid",
			env:     map[string]string{"SEALBOX_DEV": "true", "SEALBOX_MAX_TEXT_BYTES": "abc"},
			wantErr: true,
		},
		{
			name: "custom default views",
			env:  map[string]string{"SEALBOX_DEV": "true", "SEALBOX_DEFAULT_VIEWS": "5"},
			want: SecretConfig{MaxTextBytes: 65536, DefaultViews: 5, MaxViews: 100, DefaultExpiry: 24 * time.Hour, MaxExpiry: 7 * 24 * time.Hour, MaxFailedAttempts: 0},
		},
		{
			name:    "default views zero is invalid",
			env:     map[string]string{"SEALBOX_DEV": "true", "SEALBOX_DEFAULT_VIEWS": "0"},
			wantErr: true,
		},
		{
			name:    "default views over max is invalid",
			env:     map[string]string{"SEALBOX_DEV": "true", "SEALBOX_DEFAULT_VIEWS": "1001"},
			wantErr: true,
		},
		{
			name: "custom max views",
			env:  map[string]string{"SEALBOX_DEV": "true", "SEALBOX_MAX_VIEWS": "500", "SEALBOX_DEFAULT_VIEWS": "50"},
			want: SecretConfig{MaxTextBytes: 65536, DefaultViews: 50, MaxViews: 500, DefaultExpiry: 24 * time.Hour, MaxExpiry: 7 * 24 * time.Hour, MaxFailedAttempts: 0},
		},
		{
			name:    "max views zero is invalid",
			env:     map[string]string{"SEALBOX_DEV": "true", "SEALBOX_MAX_VIEWS": "0"},
			wantErr: true,
		},
		{
			name: "custom default expiry",
			env:  map[string]string{"SEALBOX_DEV": "true", "SEALBOX_DEFAULT_EXPIRY": "12h"},
			want: SecretConfig{MaxTextBytes: 65536, DefaultViews: 1, MaxViews: 100, DefaultExpiry: 12 * time.Hour, MaxExpiry: 7 * 24 * time.Hour, MaxFailedAttempts: 0},
		},
		{
			name:    "default expiry too short is invalid",
			env:     map[string]string{"SEALBOX_DEV": "true", "SEALBOX_DEFAULT_EXPIRY": "500ms"},
			wantErr: true,
		},
		{
			name:    "default expiry over max is invalid",
			env:     map[string]string{"SEALBOX_DEV": "true", "SEALBOX_DEFAULT_EXPIRY": "721h"},
			wantErr: true,
		},
		{
			name: "custom max expiry",
			env:  map[string]string{"SEALBOX_DEV": "true", "SEALBOX_MAX_EXPIRY": "168h"},
			want: SecretConfig{MaxTextBytes: 65536, DefaultViews: 1, MaxViews: 100, DefaultExpiry: 24 * time.Hour, MaxExpiry: 168 * time.Hour, MaxFailedAttempts: 0},
		},
		{
			name:    "max expiry zero is invalid",
			env:     map[string]string{"SEALBOX_DEV": "true", "SEALBOX_MAX_EXPIRY": "0s"},
			wantErr: true,
		},
		{
			name: "custom max failed attempts",
			env:  map[string]string{"SEALBOX_DEV": "true", "SEALBOX_MAX_FAILED_ATTEMPTS": "5"},
			want: SecretConfig{MaxTextBytes: 65536, DefaultViews: 1, MaxViews: 100, DefaultExpiry: 24 * time.Hour, MaxExpiry: 7 * 24 * time.Hour, MaxFailedAttempts: 5},
		},
		{
			name: "zero max failed attempts means off",
			env:  map[string]string{"SEALBOX_DEV": "true", "SEALBOX_MAX_FAILED_ATTEMPTS": "0"},
			want: secretDefaults,
		},
		{
			name:    "negative max failed attempts is invalid",
			env:     map[string]string{"SEALBOX_DEV": "true", "SEALBOX_MAX_FAILED_ATTEMPTS": "-1"},
			wantErr: true,
		},
		{
			name:    "max failed attempts over hard max is invalid",
			env:     map[string]string{"SEALBOX_DEV": "true", "SEALBOX_MAX_FAILED_ATTEMPTS": "21"},
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Load(env(tt.env))
			if (err != nil) != tt.wantErr {
				t.Fatalf("Load() error = %v, wantErr %v", err, tt.wantErr)
			}
			if err != nil {
				return
			}
			if diff := cmp.Diff(got.Secret, tt.want); diff != "" {
				t.Errorf("Load().Secret diff (-got +want):\n%s", diff)
			}
		})
	}
}

// TestLoadSecretLimitsIgnoredWhenZeroDrain verifies that the Secret field is
// always populated even when ShutdownDrain is zero (the zero-drain test case
// in TestLoad uses a Config literal without Secret, so this checks the
// cmpopts-free path works).
func TestLoadSecretLimitsAlwaysPopulated(t *testing.T) {
	got, err := Load(env(map[string]string{"SEALBOX_DEV": "true"}))
	if err != nil {
		t.Fatal(err)
	}
	_ = cmpopts.IgnoreFields(Config{}, "Secret")
	if got.Secret != secretDefaults {
		t.Errorf("Secret not populated with defaults: %+v", got.Secret)
	}
}

// TestLoadFromEnvExample verifies that .env.example loads successfully through
// config.Load. Every value must be parseable by time.ParseDuration and within
// hard limits.
func TestLoadFromEnvExample(t *testing.T) {
	data, err := os.ReadFile("../../.env.example")
	if err != nil {
		t.Fatalf("read .env.example: %v", err)
	}

	// Parse the file into a map.
	lines := strings.Split(string(data), "\n")
	envMap := make(map[string]string)
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, found := strings.Cut(line, "=")
		if !found {
			continue
		}
		envMap[strings.TrimSpace(key)] = strings.TrimSpace(value)
	}

	got, err := Load(env(envMap))
	if err != nil {
		t.Fatalf("Load(.env.example): %v", err)
	}

	// Verify defaults match (MaxViews/MaxExpiry differ because .env.example
	// overrides them to non-default values).
	if diff := cmp.Diff(got.Secret, secretDefaults, cmpopts.IgnoreFields(SecretConfig{}, "MaxViews", "MaxExpiry")); diff != "" {
		t.Errorf("Secret diff (-got +want):\n%s", diff)
	}
}

func TestLoadAuth(t *testing.T) {
	// 32 bytes of key material, base64 encoded: long enough for the session key.
	sessionKey := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte("k"), 32))
	validOIDC := map[string]string{
		"SEALBOX_DEV":                  "true",
		"SEALBOX_AUTH":                 "oidc",
		"SEALBOX_OIDC_ISSUER":          "https://id.example.com",
		"SEALBOX_OIDC_CLIENT_ID":       "client-id",
		"SEALBOX_OIDC_CLIENT_SECRET":   "client-secret",
		"SEALBOX_PUBLIC_URL":           "https://sealbox.example.com",
		"SEALBOX_SESSION_KEY":          sessionKey,
		"SEALBOX_AUTH_ALLOWED_DOMAINS": "Example.COM,Other.org",
		"SEALBOX_OIDC_SCOPES":          "openid email profile custom",
		"SEALBOX_SESSION_TTL":          "6h",
	}
	wantOIDC := AuthConfig{
		AuthMode:         "oidc",
		OIDCIssuer:       "https://id.example.com",
		OIDCClientID:     "client-id",
		OIDCClientSecret: "client-secret",
		OIDCScopes:       "openid email profile custom",
		AllowedDomains:   "example.com,other.org",
		PublicURL:        "https://sealbox.example.com",
		SessionKey:       bytes.Repeat([]byte("k"), 32),
		SessionTTL:       6 * time.Hour,
		SessionIdle:      SessionIdleTimeout,
	}
	validGitHub := map[string]string{
		"SEALBOX_DEV":                  "true",
		"SEALBOX_AUTH":                 "github",
		"SEALBOX_GITHUB_CLIENT_ID":     "gh-id",
		"SEALBOX_GITHUB_CLIENT_SECRET": "gh-secret",
		"SEALBOX_GITHUB_ORGS":          "acme",
		"SEALBOX_PUBLIC_URL":           "https://sealbox.example.com",
		"SEALBOX_SESSION_KEY":          sessionKey,
	}
	wantGitHub := AuthConfig{
		AuthMode:           "github",
		GitHubClientID:     "gh-id",
		GitHubClientSecret: "gh-secret",
		GitHubOrgs:         "acme",
		PublicURL:          "https://sealbox.example.com",
		SessionKey:         bytes.Repeat([]byte("k"), 32),
		SessionTTL:         DefaultSessionTTL,
		SessionIdle:        SessionIdleTimeout,
		OIDCScopes:         DefaultOIDCScopes,
	}

	tests := []struct {
		name    string
		env     map[string]string
		want    AuthConfig
		wantErr bool
	}{
		{
			name: "defaults are off",
			env:  map[string]string{"SEALBOX_DEV": "true"},
			want: authDefaults,
		},
		{
			name: "explicit off",
			env:  map[string]string{"SEALBOX_DEV": "true", "SEALBOX_AUTH": "off"},
			want: authDefaults,
		},
		{
			name:    "unknown auth mode is invalid",
			env:     map[string]string{"SEALBOX_DEV": "true", "SEALBOX_AUTH": "ldap"},
			wantErr: true,
		},
		{
			name: "oidc mode is valid with all fields",
			env:  validOIDC,
			want: wantOIDC,
		},
		{
			name:    "oidc mode without client id is invalid",
			env:     map[string]string{"SEALBOX_DEV": "true", "SEALBOX_AUTH": "oidc", "SEALBOX_OIDC_ISSUER": "https://id.example.com", "SEALBOX_OIDC_CLIENT_SECRET": "s", "SEALBOX_PUBLIC_URL": "https://sb.example.com", "SEALBOX_SESSION_KEY": sessionKey},
			wantErr: true,
		},
		{
			name:    "oidc without issuer is invalid",
			env:     map[string]string{"SEALBOX_DEV": "true", "SEALBOX_AUTH": "oidc", "SEALBOX_OIDC_CLIENT_ID": "id", "SEALBOX_OIDC_CLIENT_SECRET": "s", "SEALBOX_PUBLIC_URL": "https://sb.example.com", "SEALBOX_SESSION_KEY": sessionKey},
			wantErr: true,
		},
		{
			name:    "oidc issuer must be https",
			env:     map[string]string{"SEALBOX_DEV": "true", "SEALBOX_AUTH": "oidc", "SEALBOX_OIDC_ISSUER": "http://id.example.com", "SEALBOX_OIDC_CLIENT_ID": "id", "SEALBOX_OIDC_CLIENT_SECRET": "s", "SEALBOX_PUBLIC_URL": "https://sb.example.com", "SEALBOX_SESSION_KEY": sessionKey},
			wantErr: true,
		},
		{
			name:    "public url must be https",
			env:     map[string]string{"SEALBOX_DEV": "true", "SEALBOX_AUTH": "oidc", "SEALBOX_OIDC_ISSUER": "https://id.example.com", "SEALBOX_OIDC_CLIENT_ID": "id", "SEALBOX_OIDC_CLIENT_SECRET": "s", "SEALBOX_PUBLIC_URL": "http://sb.example.com", "SEALBOX_SESSION_KEY": sessionKey},
			wantErr: true,
		},
		{
			name:    "session key too short is invalid",
			env:     map[string]string{"SEALBOX_DEV": "true", "SEALBOX_AUTH": "oidc", "SEALBOX_OIDC_ISSUER": "https://id.example.com", "SEALBOX_OIDC_CLIENT_ID": "id", "SEALBOX_OIDC_CLIENT_SECRET": "s", "SEALBOX_PUBLIC_URL": "https://sb.example.com", "SEALBOX_SESSION_KEY": base64.StdEncoding.EncodeToString([]byte("short"))},
			wantErr: true,
		},
		{
			name:    "session key not base64 is invalid",
			env:     map[string]string{"SEALBOX_DEV": "true", "SEALBOX_AUTH": "oidc", "SEALBOX_OIDC_ISSUER": "https://id.example.com", "SEALBOX_OIDC_CLIENT_ID": "id", "SEALBOX_OIDC_CLIENT_SECRET": "s", "SEALBOX_PUBLIC_URL": "https://sb.example.com", "SEALBOX_SESSION_KEY": "not base64!!"},
			wantErr: true,
		},
		{
			name:    "session ttl over the max is invalid",
			env:     map[string]string{"SEALBOX_DEV": "true", "SEALBOX_AUTH": "oidc", "SEALBOX_OIDC_ISSUER": "https://id.example.com", "SEALBOX_OIDC_CLIENT_ID": "id", "SEALBOX_OIDC_CLIENT_SECRET": "s", "SEALBOX_PUBLIC_URL": "https://sb.example.com", "SEALBOX_SESSION_KEY": sessionKey, "SEALBOX_SESSION_TTL": "8d"},
			wantErr: true,
		},
		{
			name:    "session ttl not a duration is invalid",
			env:     map[string]string{"SEALBOX_DEV": "true", "SEALBOX_AUTH": "oidc", "SEALBOX_OIDC_ISSUER": "https://id.example.com", "SEALBOX_OIDC_CLIENT_ID": "id", "SEALBOX_OIDC_CLIENT_SECRET": "s", "SEALBOX_PUBLIC_URL": "https://sb.example.com", "SEALBOX_SESSION_KEY": sessionKey, "SEALBOX_SESSION_TTL": "12"},
			wantErr: true,
		},
		{
			name: "github mode is valid with orgs",
			env:  validGitHub,
			want: wantGitHub,
		},
		{
			name:    "github without orgs and without allow-any is invalid",
			env:     map[string]string{"SEALBOX_DEV": "true", "SEALBOX_AUTH": "github", "SEALBOX_GITHUB_CLIENT_ID": "gh-id", "SEALBOX_GITHUB_CLIENT_SECRET": "gh-secret", "SEALBOX_PUBLIC_URL": "https://sb.example.com", "SEALBOX_SESSION_KEY": sessionKey},
			wantErr: true,
		},
		{
			name: "github with allow-any and no orgs is valid",
			env:  map[string]string{"SEALBOX_DEV": "true", "SEALBOX_AUTH": "github", "SEALBOX_GITHUB_CLIENT_ID": "gh-id", "SEALBOX_GITHUB_CLIENT_SECRET": "gh-secret", "SEALBOX_GITHUB_ALLOW_ANY": "true", "SEALBOX_PUBLIC_URL": "https://sealbox.example.com", "SEALBOX_SESSION_KEY": sessionKey},
			want: func() AuthConfig {
				a := wantGitHub
				a.GitHubOrgs = ""
				a.GitHubAllowAny = true
				return a
			}(),
		},
		{
			name:    "github allow-any invalid value is invalid",
			env:     map[string]string{"SEALBOX_DEV": "true", "SEALBOX_AUTH": "github", "SEALBOX_GITHUB_CLIENT_ID": "gh-id", "SEALBOX_GITHUB_CLIENT_SECRET": "gh-secret", "SEALBOX_GITHUB_ALLOW_ANY": "maybe", "SEALBOX_PUBLIC_URL": "https://sb.example.com", "SEALBOX_SESSION_KEY": sessionKey},
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Load(env(tt.env))
			if (err != nil) != tt.wantErr {
				t.Fatalf("Load() error = %v, wantErr %v", err, tt.wantErr)
			}
			if err != nil {
				return
			}
			if diff := cmp.Diff(got.Auth, tt.want); diff != "" {
				t.Errorf("Load().Auth diff (-got +want):\n%s", diff)
			}
		})
	}
}

// TestLoadAuthSecretFromFile covers the _FILE variants: the file content wins
// over the inline value and is trimmed of a trailing newline.
func TestLoadAuthSecretFromFile(t *testing.T) {
	dir := t.TempDir()
	keyFile := filepath.Join(dir, "session.key")
	if err := os.WriteFile(keyFile, []byte(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte("k"), 32))+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	secretFile := filepath.Join(dir, "oidc.secret")
	if err := os.WriteFile(secretFile, []byte("file-secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	got, err := Load(env(map[string]string{
		"SEALBOX_DEV":                     "true",
		"SEALBOX_AUTH":                    "oidc",
		"SEALBOX_OIDC_ISSUER":             "https://id.example.com",
		"SEALBOX_OIDC_CLIENT_ID":          "client-id",
		"SEALBOX_OIDC_CLIENT_SECRET":      "inline-secret",
		"SEALBOX_OIDC_CLIENT_SECRET_FILE": secretFile,
		"SEALBOX_PUBLIC_URL":              "https://sb.example.com",
		"SEALBOX_SESSION_KEY_FILE":        keyFile,
	}))
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if got.Auth.OIDCClientSecret != "file-secret" {
		t.Errorf("file secret did not win: %q", got.Auth.OIDCClientSecret)
	}
	if !bytes.Equal(got.Auth.SessionKey, bytes.Repeat([]byte("k"), 32)) {
		t.Errorf("session key from file: %x", got.Auth.SessionKey)
	}
}

// TestLoadAuthSecretFileMissing checks that a _FILE pointing at a missing file
// is a startup error.
func TestLoadAuthSecretFileMissing(t *testing.T) {
	_, err := Load(env(map[string]string{
		"SEALBOX_DEV":              "true",
		"SEALBOX_AUTH":             "oidc",
		"SEALBOX_OIDC_ISSUER":      "https://id.example.com",
		"SEALBOX_OIDC_CLIENT_ID":   "client-id",
		"SEALBOX_PUBLIC_URL":       "https://sb.example.com",
		"SEALBOX_SESSION_KEY_FILE": filepath.Join(t.TempDir(), "missing.key"),
	}))
	if err == nil {
		t.Fatal("missing secret file must be an error")
	}
}

// TestLoadAuthErrorNeverLeaksSecrets checks that no auth error message echoes
// a client secret or session key value.
func TestLoadAuthErrorNeverLeaksSecrets(t *testing.T) {
	sessionKey := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte("k"), 32))
	_, err := Load(env(map[string]string{
		"SEALBOX_DEV":                "true",
		"SEALBOX_AUTH":               "oidc",
		"SEALBOX_OIDC_ISSUER":        "https://id.example.com",
		"SEALBOX_OIDC_CLIENT_ID":     "client-id",
		"SEALBOX_OIDC_CLIENT_SECRET": "super-secret-value",
		"SEALBOX_PUBLIC_URL":         "https://sb.example.com",
		"SEALBOX_SESSION_KEY":        sessionKey,
		"SEALBOX_SESSION_TTL":        "bogus",
	}))
	if err == nil {
		t.Fatal("expected an error")
	}
	if strings.Contains(err.Error(), "super-secret-value") || strings.Contains(err.Error(), sessionKey) {
		t.Errorf("error leaks a secret: %v", err)
	}
}
