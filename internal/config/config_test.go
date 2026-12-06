package config

import (
	"log/slog"
	"maps"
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
	MaxFileBytes:      100 << 20,
	MaxUploadBytes:    128 << 20,
	MaxFiles:          10,
}

var rateLimitDefaults = RateLimitConfig{
	CreatePerIP:          30,
	PendingPerIP:         5,
	ReadPerMinute:        10,
	FailedReadsPerMinute: 5,
	MetaPerMinute:        60,
	MaxKeys:              100000,
}

var blobDefaults = BlobConfig{
	JanitorInterval: 5 * time.Minute,
	Backend:         "fs",
	S3: S3Config{
		UseSSL: true,
	},
}

func TestLoadRateLimits(t *testing.T) {
	tests := []struct {
		name    string
		env     map[string]string
		wantErr bool
		check   func(t *testing.T, rl RateLimitConfig)
	}{
		{"create per IP", map[string]string{"SEALBOX_CREATE_PER_IP": "7"}, false, func(t *testing.T, rl RateLimitConfig) {
			if rl.CreatePerIP != 7 {
				t.Errorf("CreatePerIP = %d", rl.CreatePerIP)
			}
		}},
		{"zero is rejected", map[string]string{"SEALBOX_META_PER_MINUTE": "0"}, true, nil},
		{"above max is rejected", map[string]string{"SEALBOX_FAILED_READS_PER_MINUTE": "101"}, true, nil},
		{"not a number", map[string]string{"SEALBOX_READ_PER_MINUTE": "ten"}, true, nil},
		{"trusted proxies", map[string]string{"SEALBOX_TRUSTED_PROXIES": "10.1.2.3/8, 2001:db8::/32"}, false, func(t *testing.T, rl RateLimitConfig) {
			if len(rl.TrustedProxies) != 2 || rl.TrustedProxies[0].String() != "10.0.0.0/8" {
				t.Errorf("TrustedProxies = %v", rl.TrustedProxies)
			}
		}},
		{"bad trusted proxy", map[string]string{"SEALBOX_TRUSTED_PROXIES": "10.0.0.0/8,proxy"}, true, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := map[string]string{"SEALBOX_DEV": "true"}
			for k, v := range tt.env {
				e[k] = v
			}
			cfg, err := Load(env(e))
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if err == nil && tt.check != nil {
				tt.check(t, cfg.RateLimit)
			}
		})
	}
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
			want: Config{Addr: ":8080", MetricsAddr: ":9090", LogLevel: slog.LevelInfo, ShutdownDrain: 5 * time.Second, Dev: true, Secret: secretDefaults, RateLimit: rateLimitDefaults, Blob: blobDefaults},
		},
		{
			name: "custom addr",
			env:  map[string]string{"SEALBOX_DEV": "true", "SEALBOX_ADDR": ":9000"},
			want: Config{Addr: ":9000", MetricsAddr: ":9090", LogLevel: slog.LevelInfo, ShutdownDrain: 5 * time.Second, Dev: true, Secret: secretDefaults, RateLimit: rateLimitDefaults, Blob: blobDefaults},
		},
		{
			name: "custom metrics addr",
			env:  map[string]string{"SEALBOX_DEV": "true", "SEALBOX_METRICS_ADDR": "127.0.0.1:9100"},
			want: Config{Addr: ":8080", MetricsAddr: "127.0.0.1:9100", LogLevel: slog.LevelInfo, ShutdownDrain: 5 * time.Second, Dev: true, Secret: secretDefaults, RateLimit: rateLimitDefaults, Blob: blobDefaults},
		},
		{
			name:    "metrics addr equal to app addr is invalid",
			env:     map[string]string{"SEALBOX_DEV": "true", "SEALBOX_ADDR": ":9090"},
			wantErr: true,
		},
		{
			name: "drain as a duration",
			env:  map[string]string{"SEALBOX_DEV": "true", "SEALBOX_SHUTDOWN_DRAIN": "250ms"},
			want: Config{Addr: ":8080", MetricsAddr: ":9090", LogLevel: slog.LevelInfo, ShutdownDrain: 250 * time.Millisecond, Dev: true, Secret: secretDefaults, RateLimit: rateLimitDefaults, Blob: blobDefaults},
		},
		{
			name: "zero drain",
			env:  map[string]string{"SEALBOX_DEV": "true", "SEALBOX_SHUTDOWN_DRAIN": "0s"},
			want: Config{Addr: ":8080", MetricsAddr: ":9090", LogLevel: slog.LevelInfo, ShutdownDrain: 0, Dev: true, Secret: secretDefaults, RateLimit: rateLimitDefaults, Blob: blobDefaults},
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
			want: Config{Addr: "127.0.0.1:0", MetricsAddr: "127.0.0.1:0", LogLevel: slog.LevelInfo, ShutdownDrain: 5 * time.Second, Dev: true, Secret: secretDefaults, RateLimit: rateLimitDefaults, Blob: blobDefaults},
		},
		{
			name:    "metrics addr without port is invalid",
			env:     map[string]string{"SEALBOX_DEV": "true", "SEALBOX_METRICS_ADDR": "localhost"},
			wantErr: true,
		},
		{
			name: "host port addr",
			env:  map[string]string{"SEALBOX_DEV": "true", "SEALBOX_ADDR": "127.0.0.1:8080"},
			want: Config{Addr: "127.0.0.1:8080", MetricsAddr: ":9090", LogLevel: slog.LevelInfo, ShutdownDrain: 5 * time.Second, Dev: true, Secret: secretDefaults, RateLimit: rateLimitDefaults, Blob: blobDefaults},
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
			want: Config{Addr: ":8080", MetricsAddr: ":9090", LogLevel: slog.LevelDebug, ShutdownDrain: 5 * time.Second, Dev: true, Secret: secretDefaults, RateLimit: rateLimitDefaults, Blob: blobDefaults},
		},
		{
			name: "warn log level",
			env:  map[string]string{"SEALBOX_DEV": "true", "SEALBOX_LOG_LEVEL": "warn"},
			want: Config{Addr: ":8080", MetricsAddr: ":9090", LogLevel: slog.LevelWarn, ShutdownDrain: 5 * time.Second, Dev: true, Secret: secretDefaults, RateLimit: rateLimitDefaults, Blob: blobDefaults},
		},
		{
			name: "log level is case insensitive",
			env:  map[string]string{"SEALBOX_DEV": "true", "SEALBOX_LOG_LEVEL": "ERROR"},
			want: Config{Addr: ":8080", MetricsAddr: ":9090", LogLevel: slog.LevelError, ShutdownDrain: 5 * time.Second, Dev: true, Secret: secretDefaults, RateLimit: rateLimitDefaults, Blob: blobDefaults},
		},
		{
			name:    "unknown log level is an error",
			env:     map[string]string{"SEALBOX_DEV": "true", "SEALBOX_LOG_LEVEL": "loud"},
			wantErr: true,
		},
		{
			name: "empty log level falls back to info",
			env:  map[string]string{"SEALBOX_DEV": "true", "SEALBOX_LOG_LEVEL": ""},
			want: Config{Addr: ":8080", MetricsAddr: ":9090", LogLevel: slog.LevelInfo, ShutdownDrain: 5 * time.Second, Dev: true, Secret: secretDefaults, RateLimit: rateLimitDefaults, Blob: blobDefaults},
		},
		{
			name:    "no Valkey URL and no DEV is invalid",
			env:     map[string]string{},
			wantErr: true,
		},
		{
			name: "Valkey URL without DEV is valid",
			env:  map[string]string{"SEALBOX_VALKEY_URL": "redis://localhost:6379/0"},
			want: Config{Addr: ":8080", MetricsAddr: ":9090", LogLevel: slog.LevelInfo, ShutdownDrain: 5 * time.Second, ValkeyURL: "redis://localhost:6379/0", Secret: secretDefaults, RateLimit: rateLimitDefaults, Blob: blobDefaults},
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
			env:  map[string]string{"SEALBOX_VALKEY_URL": "redis://user:secretpass@valkey:6379/2"},                                                                                                                                                    //nolint:gosec // test fixture, not a real credential
			want: Config{Addr: ":8080", MetricsAddr: ":9090", LogLevel: slog.LevelInfo, ShutdownDrain: 5 * time.Second, ValkeyURL: "redis://user:secretpass@valkey:6379/2", Secret: secretDefaults, RateLimit: rateLimitDefaults, Blob: blobDefaults}, //nolint:gosec // test fixture, not a real credential
		},
		{
			name: "SEALBOX_DEV is case-insensitive true",
			env:  map[string]string{"SEALBOX_DEV": "TRUE"},
			want: Config{Addr: ":8080", MetricsAddr: ":9090", LogLevel: slog.LevelInfo, ShutdownDrain: 5 * time.Second, Dev: true, Secret: secretDefaults, RateLimit: rateLimitDefaults, Blob: blobDefaults},
		},
		{
			name: "SEALBOX_DEV false is valid",
			env:  map[string]string{"SEALBOX_DEV": "false", "SEALBOX_VALKEY_URL": "redis://localhost:6379/0"},
			want: Config{Addr: ":8080", MetricsAddr: ":9090", LogLevel: slog.LevelInfo, ShutdownDrain: 5 * time.Second, ValkeyURL: "redis://localhost:6379/0", Secret: secretDefaults, RateLimit: rateLimitDefaults, Blob: blobDefaults},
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
			want: SecretConfig{MaxTextBytes: 32768, DefaultViews: 1, MaxViews: 100, DefaultExpiry: 24 * time.Hour, MaxExpiry: 7 * 24 * time.Hour, MaxFailedAttempts: 0, MaxFileBytes: 100 << 20, MaxUploadBytes: 128 << 20, MaxFiles: 10},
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
			want: SecretConfig{MaxTextBytes: 65536, DefaultViews: 5, MaxViews: 100, DefaultExpiry: 24 * time.Hour, MaxExpiry: 7 * 24 * time.Hour, MaxFailedAttempts: 0, MaxFileBytes: 100 << 20, MaxUploadBytes: 128 << 20, MaxFiles: 10},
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
			want: SecretConfig{MaxTextBytes: 65536, DefaultViews: 50, MaxViews: 500, DefaultExpiry: 24 * time.Hour, MaxExpiry: 7 * 24 * time.Hour, MaxFailedAttempts: 0, MaxFileBytes: 100 << 20, MaxUploadBytes: 128 << 20, MaxFiles: 10},
		},
		{
			name:    "max views zero is invalid",
			env:     map[string]string{"SEALBOX_DEV": "true", "SEALBOX_MAX_VIEWS": "0"},
			wantErr: true,
		},
		{
			name: "custom default expiry",
			env:  map[string]string{"SEALBOX_DEV": "true", "SEALBOX_DEFAULT_EXPIRY": "12h"},
			want: SecretConfig{MaxTextBytes: 65536, DefaultViews: 1, MaxViews: 100, DefaultExpiry: 12 * time.Hour, MaxExpiry: 7 * 24 * time.Hour, MaxFailedAttempts: 0, MaxFileBytes: 100 << 20, MaxUploadBytes: 128 << 20, MaxFiles: 10},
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
			want: SecretConfig{MaxTextBytes: 65536, DefaultViews: 1, MaxViews: 100, DefaultExpiry: 24 * time.Hour, MaxExpiry: 168 * time.Hour, MaxFailedAttempts: 0, MaxFileBytes: 100 << 20, MaxUploadBytes: 128 << 20, MaxFiles: 10},
		},
		{
			name:    "max expiry zero is invalid",
			env:     map[string]string{"SEALBOX_DEV": "true", "SEALBOX_MAX_EXPIRY": "0s"},
			wantErr: true,
		},
		{
			name: "custom max failed attempts",
			env:  map[string]string{"SEALBOX_DEV": "true", "SEALBOX_MAX_FAILED_ATTEMPTS": "5"},
			want: SecretConfig{MaxTextBytes: 65536, DefaultViews: 1, MaxViews: 100, DefaultExpiry: 24 * time.Hour, MaxExpiry: 7 * 24 * time.Hour, MaxFailedAttempts: 5, MaxFileBytes: 100 << 20, MaxUploadBytes: 128 << 20, MaxFiles: 10},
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

	// Replace the example's blob dir with a test-owned temp dir so Load's
	// existence/writability check passes without touching the filesystem.
	got, err := Load(func(k string) string {
		if k == "SEALBOX_BLOB_DIR" {
			return t.TempDir()
		}
		return envMap[k]
	})
	if err != nil {
		t.Fatalf("Load(.env.example): %v", err)
	}

	// Verify defaults match (MaxViews/MaxExpiry differ because .env.example
	// overrides them to non-default values).
	if diff := cmp.Diff(got.Secret, secretDefaults, cmpopts.IgnoreFields(SecretConfig{}, "MaxViews", "MaxExpiry")); diff != "" {
		t.Errorf("Secret diff (-got +want):\n%s", diff)
	}
}

// TestLoadBlobConfig exercises the blob store env validation (§6.2):
// backend selection, SEALBOX_BLOB_DIR checks and the janitor interval.
func TestLoadBlobConfig(t *testing.T) {
	writableDir := t.TempDir()

	tests := []struct {
		name    string
		env     map[string]string
		wantErr bool
		check   func(t *testing.T, bc BlobConfig)
	}{
		{
			name: "defaults",
			env:  map[string]string{},
			check: func(t *testing.T, bc BlobConfig) {
				if bc.Backend != "fs" {
					t.Errorf("Backend = %q, want fs", bc.Backend)
				}
				if bc.JanitorInterval != 5*time.Minute {
					t.Errorf("JanitorInterval = %v, want 5m", bc.JanitorInterval)
				}
			},
		},
		{
			name:    "unknown backend rejected",
			env:     map[string]string{"SEALBOX_BLOB_BACKEND": "gcs"},
			wantErr: true,
		},
		{
			name:    "relative blob dir rejected",
			env:     map[string]string{"SEALBOX_BLOB_DIR": "data/blobs"},
			wantErr: true,
		},
		{
			name:    "missing blob dir rejected",
			env:     map[string]string{"SEALBOX_BLOB_DIR": "/nonexistent/path"},
			wantErr: true,
		},
		{
			name:    "blob dir that is a file rejected",
			env:     map[string]string{"SEALBOX_BLOB_DIR": writableDir + "/afile"},
			wantErr: true,
		},
		{
			name: "valid blob dir accepted",
			env:  map[string]string{"SEALBOX_BLOB_DIR": writableDir},
			check: func(t *testing.T, bc BlobConfig) {
				if bc.Dir != writableDir {
					t.Errorf("Dir = %q, want %q", bc.Dir, writableDir)
				}
			},
		},
		{
			name:    "s3 backend without endpoint rejected",
			env:     map[string]string{"SEALBOX_BLOB_BACKEND": "s3"},
			wantErr: true,
		},
		{
			name:    "s3 backend without bucket rejected",
			env:     map[string]string{"SEALBOX_BLOB_BACKEND": "s3", "SEALBOX_S3_ENDPOINT": "minio:9000"},
			wantErr: true,
		},
		{
			name: "s3 backend with endpoint and bucket accepted",
			env:  map[string]string{"SEALBOX_BLOB_BACKEND": "s3", "SEALBOX_S3_ENDPOINT": "minio:9000", "SEALBOX_S3_BUCKET": "sealbox"},
			check: func(t *testing.T, bc BlobConfig) {
				if bc.Backend != "s3" || bc.S3.Endpoint != "minio:9000" || bc.S3.Bucket != "sealbox" {
					t.Errorf("S3 config = %+v", bc.S3)
				}
			},
		},
		{
			name: "janitor interval zero disables sweep",
			env:  map[string]string{"SEALBOX_JANITOR_INTERVAL": "0s"},
			check: func(t *testing.T, bc BlobConfig) {
				if bc.JanitorInterval != 0 {
					t.Errorf("JanitorInterval = %v, want 0", bc.JanitorInterval)
				}
			},
		},
		{
			name:    "janitor interval over one hour rejected",
			env:     map[string]string{"SEALBOX_JANITOR_INTERVAL": "2h"},
			wantErr: true,
		},
		{
			name:    "janitor interval negative rejected",
			env:     map[string]string{"SEALBOX_JANITOR_INTERVAL": "-5m"},
			wantErr: true,
		},
		{
			name:    "janitor interval unparseable rejected",
			env:     map[string]string{"SEALBOX_JANITOR_INTERVAL": "whenever"},
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			afile := filepath.Join(writableDir, "afile")
			if tt.env["SEALBOX_BLOB_DIR"] == afile {
				f, err := os.Create(afile) //nolint:gosec // path built from t.TempDir in the same function
				if err != nil {
					t.Fatal(err)
				}
				_ = f.Close()
			}
			// The blob settings are independent of the store: run on the
			// in-memory store so a missing Valkey URL is not the error.
			e := map[string]string{"SEALBOX_DEV": "true"}
			maps.Copy(e, tt.env)
			got, err := Load(env(e))
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if err == nil && tt.check != nil {
				tt.check(t, got.Blob)
			}
		})
	}
}
