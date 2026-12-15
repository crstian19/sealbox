package config

import (
	"bytes"
	"encoding/base64"
	"log/slog"
	"maps"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/crstian19/sealbox/internal/audit"
	"github.com/crstian19/sealbox/internal/secret"
	"github.com/crstian19/sealbox/internal/suite1"
)

func env(pairs map[string]string) func(string) string {
	return func(k string) string { return pairs[k] }
}

// secretDefaults is the SecretConfig that Load populates when no secret-limit
// env vars are set.
var secretDefaults = secret.Config{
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

var authDefaults = AuthConfig{
	AuthMode:     "off",
	OIDCScopes:   DefaultOIDCScopes,
	SessionTTL:   DefaultSessionTTL,
	GitHubURL:    "https://github.com",
	GitHubAPIURL: "https://api.github.com",
}

var rateLimitDefaults = secret.RateLimitConfig{
	CallsPerMinute:            300,
	CreatePerIP:               30,
	PendingPerIP:              5,
	ReadPerMinute:             10,
	FailedReadsPerMinute:      5,
	FailedReadsPerIDPerMinute: 50,
	MetaPerMinute:             60,
	UploadBytesPerIPPerHour:   DefaultUploadBytesPerIPPerHour,
}

var requestDefaults = secret.RequestConfig{
	MaxTextBytes:   65536,
	MaxTTL:         30 * 24 * time.Hour,
	MaxFileBytes:   100 << 20,
	MaxUploadBytes: 128 << 20,
	MaxFiles:       10,
}

var blobDefaults = BlobConfig{
	JanitorInterval: 5 * time.Minute,
	Backend:         "fs",
	S3: S3Config{
		UseSSL: true,
	},
}

var auditDefaults = audit.Config{
	Mode: "off",
}

var brandDefaults = BrandConfig{
	Name:        "sealbox",
	DefaultLang: "en",
	BrandPreset: "terminal",
	ThemePicker: true,
	ThemeStyle:  "neutral",
	Intro:       "short",
}

func TestLoadRateLimits(t *testing.T) {
	tests := []struct {
		name    string
		env     map[string]string
		wantErr bool
		check   func(t *testing.T, rl secret.RateLimitConfig)
	}{
		{"create per IP", map[string]string{"SEALBOX_CREATE_PER_IP": "7"}, false, func(t *testing.T, rl secret.RateLimitConfig) {
			if rl.CreatePerIP != 7 {
				t.Errorf("CreatePerIP = %d", rl.CreatePerIP)
			}
		}},
		{"calls per minute", map[string]string{"SEALBOX_CALLS_PER_MINUTE": "900"}, false, func(t *testing.T, rl secret.RateLimitConfig) {
			if rl.CallsPerMinute != 900 {
				t.Errorf("CallsPerMinute = %d", rl.CallsPerMinute)
			}
		}},
		{"calls cannot be turned off", map[string]string{"SEALBOX_CALLS_PER_MINUTE": "0"}, true, nil},
		{"zero is rejected", map[string]string{"SEALBOX_META_PER_MINUTE": "0"}, true, nil},
		{"above max is rejected", map[string]string{"SEALBOX_FAILED_READS_PER_MINUTE": "101"}, true, nil},
		{"failed reads per id derives from per-IP", map[string]string{"SEALBOX_FAILED_READS_PER_MINUTE": "8"}, false, func(t *testing.T, rl secret.RateLimitConfig) {
			if rl.FailedReadsPerIDPerMinute != 80 {
				t.Errorf("FailedReadsPerIDPerMinute = %d, want 80 (10× per-IP)", rl.FailedReadsPerIDPerMinute)
			}
		}},
		{"failed reads per id set explicitly", map[string]string{"SEALBOX_FAILED_READS_PER_ID_PER_MINUTE": "200"}, false, func(t *testing.T, rl secret.RateLimitConfig) {
			if rl.FailedReadsPerIDPerMinute != 200 {
				t.Errorf("FailedReadsPerIDPerMinute = %d, want 200", rl.FailedReadsPerIDPerMinute)
			}
		}},
		{"failed reads per id below per-IP is rejected", map[string]string{"SEALBOX_FAILED_READS_PER_ID_PER_MINUTE": "5"}, true, nil},
		{"not a number", map[string]string{"SEALBOX_READ_PER_MINUTE": "ten"}, true, nil},
		{"trusted proxies", map[string]string{"SEALBOX_TRUSTED_PROXIES": "10.1.2.3/8, 2001:db8::/32"}, false, func(t *testing.T, rl secret.RateLimitConfig) {
			if len(rl.TrustedProxies) != 2 || rl.TrustedProxies[0].String() != "10.0.0.0/8" {
				t.Errorf("TrustedProxies = %v", rl.TrustedProxies)
			}
		}},
		{"bad trusted proxy", map[string]string{"SEALBOX_TRUSTED_PROXIES": "10.0.0.0/8,proxy"}, true, nil},
		{"upload quota off", map[string]string{"SEALBOX_UPLOAD_BYTES_PER_IP_PER_HOUR": "0"}, false, func(t *testing.T, rl secret.RateLimitConfig) {
			if rl.UploadBytesPerIPPerHour != 0 {
				t.Errorf("UploadBytesPerIPPerHour = %d, want 0 (off)", rl.UploadBytesPerIPPerHour)
			}
		}},
		{"upload quota set", map[string]string{"SEALBOX_UPLOAD_BYTES_PER_IP_PER_HOUR": "1048576"}, false, func(t *testing.T, rl secret.RateLimitConfig) {
			if rl.UploadBytesPerIPPerHour != 1<<20 {
				t.Errorf("UploadBytesPerIPPerHour = %d, want %d", rl.UploadBytesPerIPPerHour, 1<<20)
			}
		}},
		{"upload quota above max is rejected", map[string]string{"SEALBOX_UPLOAD_BYTES_PER_IP_PER_HOUR": "1099511627777"}, true, nil},
		{"upload quota below one text secret is rejected", map[string]string{"SEALBOX_UPLOAD_BYTES_PER_IP_PER_HOUR": "143389"}, true, nil},
		{"upload quota negative is rejected", map[string]string{"SEALBOX_UPLOAD_BYTES_PER_IP_PER_HOUR": "-1"}, true, nil},
		{"upload quota not a number", map[string]string{"SEALBOX_UPLOAD_BYTES_PER_IP_PER_HOUR": "1GiB"}, true, nil},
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
			want: Config{Addr: ":8080", MetricsAddr: ":9090", LogLevel: slog.LevelInfo, ShutdownDrain: 5 * time.Second, Dev: true, Secret: secretDefaults, Request: requestDefaults, RateLimit: rateLimitDefaults, RateLimitMaxKeys: 100000, MaxStoredBytes: DefaultMaxStoredBytes, Blob: blobDefaults, Audit: auditDefaults, Brand: brandDefaults, Auth: authDefaults},
		},
		{
			name: "custom addr",
			env:  map[string]string{"SEALBOX_DEV": "true", "SEALBOX_ADDR": ":9000"},
			want: Config{Addr: ":9000", MetricsAddr: ":9090", LogLevel: slog.LevelInfo, ShutdownDrain: 5 * time.Second, Dev: true, Secret: secretDefaults, Request: requestDefaults, RateLimit: rateLimitDefaults, RateLimitMaxKeys: 100000, MaxStoredBytes: DefaultMaxStoredBytes, Blob: blobDefaults, Audit: auditDefaults, Brand: brandDefaults, Auth: authDefaults},
		},
		{
			name: "custom metrics addr",
			env:  map[string]string{"SEALBOX_DEV": "true", "SEALBOX_METRICS_ADDR": "127.0.0.1:9100"},
			want: Config{Addr: ":8080", MetricsAddr: "127.0.0.1:9100", LogLevel: slog.LevelInfo, ShutdownDrain: 5 * time.Second, Dev: true, Secret: secretDefaults, Request: requestDefaults, RateLimit: rateLimitDefaults, RateLimitMaxKeys: 100000, MaxStoredBytes: DefaultMaxStoredBytes, Blob: blobDefaults, Audit: auditDefaults, Brand: brandDefaults, Auth: authDefaults},
		},
		{
			name:    "metrics addr equal to app addr is invalid",
			env:     map[string]string{"SEALBOX_DEV": "true", "SEALBOX_ADDR": ":9090"},
			wantErr: true,
		},
		{
			name: "drain as a duration",
			env:  map[string]string{"SEALBOX_DEV": "true", "SEALBOX_SHUTDOWN_DRAIN": "250ms"},
			want: Config{Addr: ":8080", MetricsAddr: ":9090", LogLevel: slog.LevelInfo, ShutdownDrain: 250 * time.Millisecond, Dev: true, Secret: secretDefaults, Request: requestDefaults, RateLimit: rateLimitDefaults, RateLimitMaxKeys: 100000, MaxStoredBytes: DefaultMaxStoredBytes, Blob: blobDefaults, Audit: auditDefaults, Brand: brandDefaults, Auth: authDefaults},
		},
		{
			name: "zero drain",
			env:  map[string]string{"SEALBOX_DEV": "true", "SEALBOX_SHUTDOWN_DRAIN": "0s"},
			want: Config{Addr: ":8080", MetricsAddr: ":9090", LogLevel: slog.LevelInfo, ShutdownDrain: 0, Dev: true, Secret: secretDefaults, Request: requestDefaults, RateLimit: rateLimitDefaults, RateLimitMaxKeys: 100000, MaxStoredBytes: DefaultMaxStoredBytes, Blob: blobDefaults, Audit: auditDefaults, Brand: brandDefaults, Auth: authDefaults},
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
			want: Config{Addr: "127.0.0.1:0", MetricsAddr: "127.0.0.1:0", LogLevel: slog.LevelInfo, ShutdownDrain: 5 * time.Second, Dev: true, Secret: secretDefaults, Request: requestDefaults, RateLimit: rateLimitDefaults, RateLimitMaxKeys: 100000, MaxStoredBytes: DefaultMaxStoredBytes, Blob: blobDefaults, Audit: auditDefaults, Brand: brandDefaults, Auth: authDefaults},
		},
		{
			name:    "metrics addr without port is invalid",
			env:     map[string]string{"SEALBOX_DEV": "true", "SEALBOX_METRICS_ADDR": "localhost"},
			wantErr: true,
		},
		{
			name: "host port addr",
			env:  map[string]string{"SEALBOX_DEV": "true", "SEALBOX_ADDR": "127.0.0.1:8080"},
			want: Config{Addr: "127.0.0.1:8080", MetricsAddr: ":9090", LogLevel: slog.LevelInfo, ShutdownDrain: 5 * time.Second, Dev: true, Secret: secretDefaults, Request: requestDefaults, RateLimit: rateLimitDefaults, RateLimitMaxKeys: 100000, MaxStoredBytes: DefaultMaxStoredBytes, Blob: blobDefaults, Audit: auditDefaults, Brand: brandDefaults, Auth: authDefaults},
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
			want: Config{Addr: ":8080", MetricsAddr: ":9090", LogLevel: slog.LevelDebug, ShutdownDrain: 5 * time.Second, Dev: true, Secret: secretDefaults, Request: requestDefaults, RateLimit: rateLimitDefaults, RateLimitMaxKeys: 100000, MaxStoredBytes: DefaultMaxStoredBytes, Blob: blobDefaults, Audit: auditDefaults, Brand: brandDefaults, Auth: authDefaults},
		},
		{
			name: "warn log level",
			env:  map[string]string{"SEALBOX_DEV": "true", "SEALBOX_LOG_LEVEL": "warn"},
			want: Config{Addr: ":8080", MetricsAddr: ":9090", LogLevel: slog.LevelWarn, ShutdownDrain: 5 * time.Second, Dev: true, Secret: secretDefaults, Request: requestDefaults, RateLimit: rateLimitDefaults, RateLimitMaxKeys: 100000, MaxStoredBytes: DefaultMaxStoredBytes, Blob: blobDefaults, Audit: auditDefaults, Brand: brandDefaults, Auth: authDefaults},
		},
		{
			name: "log level is case insensitive",
			env:  map[string]string{"SEALBOX_DEV": "true", "SEALBOX_LOG_LEVEL": "ERROR"},
			want: Config{Addr: ":8080", MetricsAddr: ":9090", LogLevel: slog.LevelError, ShutdownDrain: 5 * time.Second, Dev: true, Secret: secretDefaults, Request: requestDefaults, RateLimit: rateLimitDefaults, RateLimitMaxKeys: 100000, MaxStoredBytes: DefaultMaxStoredBytes, Blob: blobDefaults, Audit: auditDefaults, Brand: brandDefaults, Auth: authDefaults},
		},
		{
			name:    "unknown log level is an error",
			env:     map[string]string{"SEALBOX_DEV": "true", "SEALBOX_LOG_LEVEL": "loud"},
			wantErr: true,
		},
		{
			name: "empty log level falls back to info",
			env:  map[string]string{"SEALBOX_DEV": "true", "SEALBOX_LOG_LEVEL": ""},
			want: Config{Addr: ":8080", MetricsAddr: ":9090", LogLevel: slog.LevelInfo, ShutdownDrain: 5 * time.Second, Dev: true, Secret: secretDefaults, Request: requestDefaults, RateLimit: rateLimitDefaults, RateLimitMaxKeys: 100000, MaxStoredBytes: DefaultMaxStoredBytes, Blob: blobDefaults, Audit: auditDefaults, Brand: brandDefaults, Auth: authDefaults},
		},
		{
			name:    "no Valkey URL and no DEV is invalid",
			env:     map[string]string{},
			wantErr: true,
		},
		{
			name: "Valkey URL without DEV is valid",
			env:  map[string]string{"SEALBOX_VALKEY_URL": "redis://localhost:6379/0"},
			want: Config{Addr: ":8080", MetricsAddr: ":9090", LogLevel: slog.LevelInfo, ShutdownDrain: 5 * time.Second, ValkeyURL: "redis://localhost:6379/0", Secret: secretDefaults, Request: requestDefaults, RateLimit: rateLimitDefaults, RateLimitMaxKeys: 100000, MaxStoredBytes: DefaultMaxStoredBytes, Blob: blobDefaults, Audit: auditDefaults, Brand: brandDefaults, Auth: authDefaults},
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
			env:  map[string]string{"SEALBOX_VALKEY_URL": "redis://user:secretpass@valkey:6379/2"},                                                                                                                                                                                                                                                                                                               //nolint:gosec // test fixture, not a real credential
			want: Config{Addr: ":8080", MetricsAddr: ":9090", LogLevel: slog.LevelInfo, ShutdownDrain: 5 * time.Second, ValkeyURL: "redis://user:secretpass@valkey:6379/2", Secret: secretDefaults, Request: requestDefaults, RateLimit: rateLimitDefaults, RateLimitMaxKeys: 100000, MaxStoredBytes: DefaultMaxStoredBytes, Blob: blobDefaults, Audit: auditDefaults, Brand: brandDefaults, Auth: authDefaults}, //nolint:gosec // test fixture, not a real credential
		},
		{
			name: "SEALBOX_DEV is case-insensitive true",
			env:  map[string]string{"SEALBOX_DEV": "TRUE"},
			want: Config{Addr: ":8080", MetricsAddr: ":9090", LogLevel: slog.LevelInfo, ShutdownDrain: 5 * time.Second, Dev: true, Secret: secretDefaults, Request: requestDefaults, RateLimit: rateLimitDefaults, RateLimitMaxKeys: 100000, MaxStoredBytes: DefaultMaxStoredBytes, Blob: blobDefaults, Audit: auditDefaults, Brand: brandDefaults, Auth: authDefaults},
		},
		{
			name: "SEALBOX_DEV false is valid",
			env:  map[string]string{"SEALBOX_DEV": "false", "SEALBOX_VALKEY_URL": "redis://localhost:6379/0"},
			want: Config{Addr: ":8080", MetricsAddr: ":9090", LogLevel: slog.LevelInfo, ShutdownDrain: 5 * time.Second, ValkeyURL: "redis://localhost:6379/0", Secret: secretDefaults, Request: requestDefaults, RateLimit: rateLimitDefaults, RateLimitMaxKeys: 100000, MaxStoredBytes: DefaultMaxStoredBytes, Blob: blobDefaults, Audit: auditDefaults, Brand: brandDefaults, Auth: authDefaults},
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

func TestLoadBrand(t *testing.T) {
	// Fixture files for the image validation: a real PNG (1x1), a real WebP
	// (minimal) and a valid SVG.
	pngData := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00\x1f\x15\xc4\x89\x00\x00\x00\nIDATx\x9cc\x00\x01\x00\x00\x05\x00\x01\r\n-\xb4\x00\x00\x00\x00IEND\xaeB\x60\x82")
	svgData := []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 32"><rect width="32" height="32"/></svg>`)
	cssData := []byte(`:root { --brand: oklch(0.5 0.2 200); }`)

	dir := t.TempDir()
	logoPath := dir + "/logo.png"
	if err := os.WriteFile(logoPath, pngData, 0o600); err != nil {
		t.Fatal(err)
	}
	iconPath := dir + "/icon.svg"
	if err := os.WriteFile(iconPath, svgData, 0o600); err != nil {
		t.Fatal(err)
	}
	cssPath := dir + "/brand.css"
	if err := os.WriteFile(cssPath, cssData, 0o600); err != nil {
		t.Fatal(err)
	}

	// A PNG renamed .svg: the content check accepts the PNG signature, so it
	// loads as image/png and never as SVG. What must be rejected is an SVG
	// file that is not valid XML, or any file whose content is none of the
	// three supported types.
	fakeSvgPath := dir + "/fake.svg"
	if err := os.WriteFile(fakeSvgPath, pngData, 0o600); err != nil {
		t.Fatal(err)
	}
	// An SVG that is not valid XML must be rejected.
	badSvgPath := dir + "/bad.svg"
	if err := os.WriteFile(badSvgPath, []byte("<svg><broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Valid XML whose root is not <svg> (it only mentions <svg> inside).
	htmlSvgPath := dir + "/html.svg"
	if err := os.WriteFile(htmlSvgPath, []byte(`<html><body><svg/><script>alert(1)</script></body></html>`), 0o600); err != nil {
		t.Fatal(err)
	}
	// Over-limit files: 257 KiB PNG-shaped and 33 KiB CSS.
	bigLogoPath := dir + "/big-logo.png"
	if err := os.WriteFile(bigLogoPath, append(append([]byte{}, pngData...), make([]byte, 256*1024+1)...), 0o600); err != nil {
		t.Fatal(err)
	}
	bigCSSPath := dir + "/big-brand.css"
	if err := os.WriteFile(bigCSSPath, make([]byte, 32*1024+1), 0o600); err != nil {
		t.Fatal(err)
	}
	// A file with none of the three signatures.
	junkPath := dir + "/junk.png"
	if err := os.WriteFile(junkPath, []byte("not an image"), 0o600); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name    string
		env     map[string]string
		check   func(*testing.T, BrandConfig)
		wantErr bool
		errText string
	}{
		{
			name: "defaults",
			env:  map[string]string{"SEALBOX_DEV": "true"},
			check: func(t *testing.T, b BrandConfig) {
				if b.Name != "sealbox" || b.DefaultLang != "en" || b.BrandPreset != "terminal" || !b.ThemePicker || b.ThemeStyle != "neutral" || len(b.Logo) != 0 || len(b.Favicon) != 0 || len(b.CSS) != 0 || len(b.FooterLinks) != 0 {
					t.Errorf("defaults wrong: %+v", b)
				}
			},
		},
		{
			name: "custom name",
			env:  map[string]string{"SEALBOX_DEV": "true", "SEALBOX_BRAND_NAME": "Acme"},
			check: func(t *testing.T, b BrandConfig) {
				if b.Name != "Acme" {
					t.Errorf("name = %q, want Acme", b.Name)
				}
			},
		},
		{
			name: "empty brand name falls back to default",
			env:  map[string]string{"SEALBOX_DEV": "true", "SEALBOX_BRAND_NAME": ""},
			check: func(t *testing.T, b BrandConfig) {
				if b.Name != "sealbox" {
					t.Errorf("name = %q, want sealbox", b.Name)
				}
			},
		},
		{
			name:    "name over 40 chars is invalid",
			env:     map[string]string{"SEALBOX_DEV": "true", "SEALBOX_BRAND_NAME": strings.Repeat("a", 41)},
			wantErr: true,
		},
		{
			name:    "name with control chars is invalid",
			env:     map[string]string{"SEALBOX_DEV": "true", "SEALBOX_BRAND_NAME": "ab\x01c"},
			wantErr: true,
		},
		{
			name:    "name with leading space is invalid",
			env:     map[string]string{"SEALBOX_DEV": "true", "SEALBOX_BRAND_NAME": " Acme"},
			wantErr: true,
		},
		{
			name: "default lang es",
			env:  map[string]string{"SEALBOX_DEV": "true", "SEALBOX_DEFAULT_LANG": "es"},
			check: func(t *testing.T, b BrandConfig) {
				if b.DefaultLang != "es" {
					t.Errorf("DefaultLang = %q, want es", b.DefaultLang)
				}
			},
		},
		{
			name: "brand preset terminal",
			env:  map[string]string{"SEALBOX_DEV": "true", "SEALBOX_BRAND_PRESET": "terminal"},
			check: func(t *testing.T, b BrandConfig) {
				if b.BrandPreset != "terminal" {
					t.Errorf("BrandPreset = %q, want terminal", b.BrandPreset)
				}
			},
		},
		{
			name: "brand preset lacre",
			env:  map[string]string{"SEALBOX_DEV": "true", "SEALBOX_BRAND_PRESET": "lacre"},
			check: func(t *testing.T, b BrandConfig) {
				if b.BrandPreset != "lacre" {
					t.Errorf("BrandPreset = %q, want lacre", b.BrandPreset)
				}
			},
		},
		{
			name: "brand preset ciruela",
			env:  map[string]string{"SEALBOX_DEV": "true", "SEALBOX_BRAND_PRESET": "ciruela"},
			check: func(t *testing.T, b BrandConfig) {
				if b.BrandPreset != "ciruela" {
					t.Errorf("BrandPreset = %q, want ciruela", b.BrandPreset)
				}
			},
		},
		{
			name: "empty brand preset falls back to terminal",
			env:  map[string]string{"SEALBOX_DEV": "true", "SEALBOX_BRAND_PRESET": ""},
			check: func(t *testing.T, b BrandConfig) {
				if b.BrandPreset != "terminal" {
					t.Errorf("BrandPreset = %q, want terminal", b.BrandPreset)
				}
			},
		},
		{
			name:    "unknown brand preset is an error",
			env:     map[string]string{"SEALBOX_DEV": "true", "SEALBOX_BRAND_PRESET": "menta"},
			wantErr: true,
			errText: "SEALBOX_BRAND_PRESET",
		},
		{
			name:    "brand preset with wrong case is an error",
			env:     map[string]string{"SEALBOX_DEV": "true", "SEALBOX_BRAND_PRESET": "Terminal"},
			wantErr: true,
			errText: "SEALBOX_BRAND_PRESET",
		},
		{
			name: "theme picker off",
			env:  map[string]string{"SEALBOX_DEV": "true", "SEALBOX_THEME_PICKER": "false"},
			check: func(t *testing.T, b BrandConfig) {
				if b.ThemePicker {
					t.Error("ThemePicker = true, want false")
				}
			},
		},
		{
			name: "default lang fr",
			env:  map[string]string{"SEALBOX_DEV": "true", "SEALBOX_DEFAULT_LANG": "fr"},
			check: func(t *testing.T, b BrandConfig) {
				if b.DefaultLang != "fr" {
					t.Errorf("DefaultLang = %q, want fr", b.DefaultLang)
				}
			},
		},
		{
			name: "theme picker on",
			env:  map[string]string{"SEALBOX_DEV": "true", "SEALBOX_THEME_PICKER": "yes"},
			check: func(t *testing.T, b BrandConfig) {
				if !b.ThemePicker {
					t.Error("ThemePicker = false, want true")
				}
			},
		},
		{
			name: "default lang de",
			env:  map[string]string{"SEALBOX_DEV": "true", "SEALBOX_DEFAULT_LANG": "de"},
			check: func(t *testing.T, b BrandConfig) {
				if b.DefaultLang != "de" {
					t.Errorf("DefaultLang = %q, want de", b.DefaultLang)
				}
			},
		},
		{
			name:    "theme picker with a non-boolean is an error",
			env:     map[string]string{"SEALBOX_DEV": "true", "SEALBOX_THEME_PICKER": "maybe"},
			wantErr: true,
			errText: "SEALBOX_THEME_PICKER",
		},
		{
			name: "theme style material",
			env:  map[string]string{"SEALBOX_DEV": "true", "SEALBOX_THEME_STYLE": "material"},
			check: func(t *testing.T, b BrandConfig) {
				if b.ThemeStyle != "material" {
					t.Errorf("ThemeStyle = %q, want material", b.ThemeStyle)
				}
			},
		},
		{
			name: "theme style neutral",
			env:  map[string]string{"SEALBOX_DEV": "true", "SEALBOX_THEME_STYLE": "neutral"},
			check: func(t *testing.T, b BrandConfig) {
				if b.ThemeStyle != "neutral" {
					t.Errorf("ThemeStyle = %q, want neutral", b.ThemeStyle)
				}
			},
		},
		{
			name:    "theme style unknown is an error",
			env:     map[string]string{"SEALBOX_DEV": "true", "SEALBOX_THEME_STYLE": "glass"},
			wantErr: true,
			errText: "SEALBOX_THEME_STYLE",
		},
		{
			name:    "theme style wrong case is an error",
			env:     map[string]string{"SEALBOX_DEV": "true", "SEALBOX_THEME_STYLE": "Neutral"},
			wantErr: true,
			errText: "SEALBOX_THEME_STYLE",
		},
		{
			name: "intro full",
			env:  map[string]string{"SEALBOX_DEV": "true", "SEALBOX_INTRO": "full"},
			check: func(t *testing.T, b BrandConfig) {
				if b.Intro != "full" {
					t.Errorf("Intro = %q, want full", b.Intro)
				}
			},
		},
		{
			name: "intro off",
			env:  map[string]string{"SEALBOX_DEV": "true", "SEALBOX_INTRO": "off"},
			check: func(t *testing.T, b BrandConfig) {
				if b.Intro != "off" {
					t.Errorf("Intro = %q, want off", b.Intro)
				}
			},
		},
		{
			name: "intro short",
			env:  map[string]string{"SEALBOX_DEV": "true", "SEALBOX_INTRO": "short"},
			check: func(t *testing.T, b BrandConfig) {
				if b.Intro != "short" {
					t.Errorf("Intro = %q, want short", b.Intro)
				}
			},
		},
		{
			name:    "intro unknown is an error",
			env:     map[string]string{"SEALBOX_DEV": "true", "SEALBOX_INTRO": "verbose"},
			wantErr: true,
			errText: "SEALBOX_INTRO",
		},
		{
			name:    "intro wrong case is an error",
			env:     map[string]string{"SEALBOX_DEV": "true", "SEALBOX_INTRO": "Full"},
			wantErr: true,
			errText: "SEALBOX_INTRO",
		},
		{
			name: "default lang pt",
			env:  map[string]string{"SEALBOX_DEV": "true", "SEALBOX_DEFAULT_LANG": "pt"},
			check: func(t *testing.T, b BrandConfig) {
				if b.DefaultLang != "pt" {
					t.Errorf("DefaultLang = %q, want pt", b.DefaultLang)
				}
			},
		},
		{
			name:    "default lang unknown is error",
			env:     map[string]string{"SEALBOX_DEV": "true", "SEALBOX_DEFAULT_LANG": "it"},
			wantErr: true,
		},
		{
			name:    "default lang region tag is error",
			env:     map[string]string{"SEALBOX_DEV": "true", "SEALBOX_DEFAULT_LANG": "pt-BR"},
			wantErr: true,
		},
		{
			name: "logo png loaded",
			env:  map[string]string{"SEALBOX_DEV": "true", "SEALBOX_BRAND_LOGO": logoPath},
			check: func(t *testing.T, b BrandConfig) {
				if !bytes.Equal(b.Logo, pngData) || b.LogoType != "image/png" {
					t.Errorf("logo mismatch: type=%q len=%d", b.LogoType, len(b.Logo))
				}
			},
		},
		{
			name:    "logo over 256 KiB is invalid",
			env:     map[string]string{"SEALBOX_DEV": "true", "SEALBOX_BRAND_LOGO": bigLogoPath},
			wantErr: true,
			errText: "256 KiB",
		},
		{
			name: "favicon svg loaded",
			env:  map[string]string{"SEALBOX_DEV": "true", "SEALBOX_BRAND_FAVICON": iconPath},
			check: func(t *testing.T, b BrandConfig) {
				if !bytes.Equal(b.Favicon, svgData) || b.FaviconType != "image/svg+xml" {
					t.Errorf("favicon mismatch: type=%q len=%d", b.FaviconType, len(b.Favicon))
				}
			},
		},
		{
			name:    "invalid svg xml is rejected",
			env:     map[string]string{"SEALBOX_DEV": "true", "SEALBOX_BRAND_FAVICON": badSvgPath},
			wantErr: true,
			errText: "valid XML",
		},
		{
			name:    "xml with a non-svg root is rejected",
			env:     map[string]string{"SEALBOX_DEV": "true", "SEALBOX_BRAND_LOGO": htmlSvgPath},
			wantErr: true,
			errText: "root element must be <svg>",
		},
		{
			name:    "a file that is none of png webp svg is rejected",
			env:     map[string]string{"SEALBOX_DEV": "true", "SEALBOX_BRAND_FAVICON": junkPath},
			wantErr: true,
			errText: "png, webp or svg",
		},
		{
			name: "a png renamed .svg loads as png",
			env:  map[string]string{"SEALBOX_DEV": "true", "SEALBOX_BRAND_LOGO": fakeSvgPath},
			check: func(t *testing.T, b BrandConfig) {
				if b.LogoType != "image/png" {
					t.Errorf("logo type = %q, want image/png", b.LogoType)
				}
			},
		},
		{
			name: "css loaded",
			env:  map[string]string{"SEALBOX_DEV": "true", "SEALBOX_BRAND_CSS": cssPath},
			check: func(t *testing.T, b BrandConfig) {
				if !bytes.Equal(b.CSS, cssData) {
					t.Errorf("css mismatch")
				}
			},
		},
		{
			name:    "css over 32 KiB is invalid",
			env:     map[string]string{"SEALBOX_DEV": "true", "SEALBOX_BRAND_CSS": bigCSSPath},
			wantErr: true,
			errText: "32 KiB",
		},
		{
			name: "footer links parsed",
			env:  map[string]string{"SEALBOX_DEV": "true", "SEALBOX_FOOTER_LINKS": "Acme|https://acme.example,Docs|https://docs.example"},
			check: func(t *testing.T, b BrandConfig) {
				if len(b.FooterLinks) != 2 || b.FooterLinks[0].Label != "Acme" || b.FooterLinks[0].URL != "https://acme.example" {
					t.Errorf("footer links wrong: %+v", b.FooterLinks)
				}
			},
		},
		{
			name:    "footer link without pipe is invalid",
			env:     map[string]string{"SEALBOX_DEV": "true", "SEALBOX_FOOTER_LINKS": "https://acme.example"},
			wantErr: true,
		},
		{
			name:    "footer link http without dev is invalid",
			env:     map[string]string{"SEALBOX_FOOTER_LINKS": "Acme|http://acme.example"},
			wantErr: true,
		},
		{
			name: "footer link http with dev is valid",
			env:  map[string]string{"SEALBOX_DEV": "true", "SEALBOX_FOOTER_LINKS": "Local|http://localhost:8080"},
			check: func(t *testing.T, b BrandConfig) {
				if len(b.FooterLinks) != 1 {
					t.Errorf("expected 1 link, got %d", len(b.FooterLinks))
				}
			},
		},
		{
			name:    "more than 5 footer links is invalid",
			env:     map[string]string{"SEALBOX_DEV": "true", "SEALBOX_FOOTER_LINKS": "A|https://a.example,B|https://b.example,C|https://c.example,D|https://d.example,E|https://e.example,F|https://f.example"},
			wantErr: true,
		},
		{
			name:    "footer label over 40 chars is invalid",
			env:     map[string]string{"SEALBOX_DEV": "true", "SEALBOX_FOOTER_LINKS": strings.Repeat("L", 41) + "|https://a.example"},
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := Load(env(tt.env))
			if (err != nil) != tt.wantErr {
				t.Fatalf("Load() error = %v, wantErr %v", err, tt.wantErr)
			}
			if tt.wantErr {
				if tt.errText != "" && err != nil && !strings.Contains(err.Error(), tt.errText) {
					t.Errorf("error %q does not contain %q", err.Error(), tt.errText)
				}
				return
			}
			tt.check(t, cfg.Brand)
		})
	}
}

func TestLoadRequestConfig(t *testing.T) {
	tests := []struct {
		name    string
		env     map[string]string
		want    secret.RequestConfig
		wantErr bool
	}{
		{
			name: "defaults",
			env:  map[string]string{"SEALBOX_DEV": "true"},
			want: requestDefaults,
		},
		{
			name: "custom max ttl",
			env:  map[string]string{"SEALBOX_DEV": "true", "SEALBOX_REQUEST_MAX_TTL": "240h"},
			want: secret.RequestConfig{MaxTextBytes: 65536, MaxTTL: 240 * time.Hour, MaxFileBytes: 100 << 20, MaxUploadBytes: 128 << 20, MaxFiles: 10},
		},
		{
			name: "max files zero flows to response limits",
			env:  map[string]string{"SEALBOX_DEV": "true", "SEALBOX_MAX_FILES": "0"},
			want: secret.RequestConfig{MaxTextBytes: 65536, MaxTTL: 30 * 24 * time.Hour, MaxFileBytes: 100 << 20, MaxUploadBytes: 128 << 20, MaxFiles: 0},
		},
		{
			name:    "max ttl too short is invalid",
			env:     map[string]string{"SEALBOX_DEV": "true", "SEALBOX_REQUEST_MAX_TTL": "500ms"},
			wantErr: true,
		},
		{
			name:    "max ttl below the default is invalid",
			env:     map[string]string{"SEALBOX_DEV": "true", "SEALBOX_REQUEST_MAX_TTL": "24h"},
			wantErr: true,
		},
		{
			name:    "max ttl over the hard max is invalid",
			env:     map[string]string{"SEALBOX_DEV": "true", "SEALBOX_REQUEST_MAX_TTL": "721h"},
			wantErr: true,
		},
		{
			name:    "max ttl not a duration is invalid",
			env:     map[string]string{"SEALBOX_DEV": "true", "SEALBOX_REQUEST_MAX_TTL": "7"},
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
			if diff := cmp.Diff(got.Request, tt.want); diff != "" {
				t.Errorf("Load().Request diff (-got +want):\n%s", diff)
			}
		})
	}
}

func TestLoadSecretLimits(t *testing.T) {
	tests := []struct {
		name    string
		env     map[string]string
		want    secret.Config
		wantErr bool
	}{
		{
			name: "defaults",
			env:  map[string]string{"SEALBOX_DEV": "true"},
			want: secretDefaults,
		},
		{
			name: "max files zero means text only",
			env:  map[string]string{"SEALBOX_DEV": "true", "SEALBOX_MAX_FILES": "0"},
			want: secret.Config{MaxTextBytes: 65536, DefaultViews: 1, MaxViews: 100, DefaultExpiry: 24 * time.Hour, MaxExpiry: 7 * 24 * time.Hour, MaxFailedAttempts: 0, MaxFileBytes: 100 << 20, MaxUploadBytes: 128 << 20, MaxFiles: 0},
		},
		{
			name:    "negative max files is invalid",
			env:     map[string]string{"SEALBOX_DEV": "true", "SEALBOX_MAX_FILES": "-1"},
			wantErr: true,
		},
		{
			name:    "max files over hard max is invalid",
			env:     map[string]string{"SEALBOX_DEV": "true", "SEALBOX_MAX_FILES": "51"},
			wantErr: true,
		},
		{
			name: "custom max text bytes",
			env:  map[string]string{"SEALBOX_DEV": "true", "SEALBOX_MAX_TEXT_BYTES": "32768"},
			want: secret.Config{MaxTextBytes: 32768, DefaultViews: 1, MaxViews: 100, DefaultExpiry: 24 * time.Hour, MaxExpiry: 7 * 24 * time.Hour, MaxFailedAttempts: 0, MaxFileBytes: 100 << 20, MaxUploadBytes: 128 << 20, MaxFiles: 10},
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
			want: secret.Config{MaxTextBytes: 65536, DefaultViews: 5, MaxViews: 100, DefaultExpiry: 24 * time.Hour, MaxExpiry: 7 * 24 * time.Hour, MaxFailedAttempts: 0, MaxFileBytes: 100 << 20, MaxUploadBytes: 128 << 20, MaxFiles: 10},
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
			want: secret.Config{MaxTextBytes: 65536, DefaultViews: 50, MaxViews: 500, DefaultExpiry: 24 * time.Hour, MaxExpiry: 7 * 24 * time.Hour, MaxFailedAttempts: 0, MaxFileBytes: 100 << 20, MaxUploadBytes: 128 << 20, MaxFiles: 10},
		},
		{
			name:    "max views zero is invalid",
			env:     map[string]string{"SEALBOX_DEV": "true", "SEALBOX_MAX_VIEWS": "0"},
			wantErr: true,
		},
		{
			name: "custom default expiry",
			env:  map[string]string{"SEALBOX_DEV": "true", "SEALBOX_DEFAULT_EXPIRY": "12h"},
			want: secret.Config{MaxTextBytes: 65536, DefaultViews: 1, MaxViews: 100, DefaultExpiry: 12 * time.Hour, MaxExpiry: 7 * 24 * time.Hour, MaxFailedAttempts: 0, MaxFileBytes: 100 << 20, MaxUploadBytes: 128 << 20, MaxFiles: 10},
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
			want: secret.Config{MaxTextBytes: 65536, DefaultViews: 1, MaxViews: 100, DefaultExpiry: 24 * time.Hour, MaxExpiry: 168 * time.Hour, MaxFailedAttempts: 0, MaxFileBytes: 100 << 20, MaxUploadBytes: 128 << 20, MaxFiles: 10},
		},
		{
			name:    "max expiry zero is invalid",
			env:     map[string]string{"SEALBOX_DEV": "true", "SEALBOX_MAX_EXPIRY": "0s"},
			wantErr: true,
		},
		{
			name: "custom max failed attempts",
			env:  map[string]string{"SEALBOX_DEV": "true", "SEALBOX_MAX_FAILED_ATTEMPTS": "5"},
			want: secret.Config{MaxTextBytes: 65536, DefaultViews: 1, MaxViews: 100, DefaultExpiry: 24 * time.Hour, MaxExpiry: 7 * 24 * time.Hour, MaxFailedAttempts: 5, MaxFileBytes: 100 << 20, MaxUploadBytes: 128 << 20, MaxFiles: 10},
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
// TestLoadStoreLimits exercises the global stored-bytes cap (§9): the default,
// 0 turning it off like the other byte limits, and the hard ceiling a typo
// cannot pass.
func TestLoadStoreLimits(t *testing.T) {
	tests := []struct {
		name    string
		env     map[string]string
		want    int64
		wantErr bool
	}{
		{"default", map[string]string{}, DefaultMaxStoredBytes, false},
		{"off", map[string]string{"SEALBOX_MAX_STORED_BYTES": "0"}, 0, false},
		{"exact", map[string]string{"SEALBOX_MAX_STORED_BYTES": "1073741824"}, 1 << 30, false},
		{"ceiling", map[string]string{"SEALBOX_MAX_STORED_BYTES": "1125899906842624"}, StoredBytesCeiling, false},
		{"above the ceiling", map[string]string{"SEALBOX_MAX_STORED_BYTES": "1125899906842625"}, 0, true},
		{"below one text secret", map[string]string{"SEALBOX_MAX_STORED_BYTES": "143389"}, 0, true},
		{"one text secret", map[string]string{"SEALBOX_MAX_STORED_BYTES": "143390"}, 143390, false},
		{"negative", map[string]string{"SEALBOX_MAX_STORED_BYTES": "-1"}, 0, true},
		{"not a number", map[string]string{"SEALBOX_MAX_STORED_BYTES": "100GiB"}, 0, true},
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
			if err == nil && cfg.MaxStoredBytes != tt.want {
				t.Errorf("MaxStoredBytes = %d, want %d", cfg.MaxStoredBytes, tt.want)
			}
		})
	}
}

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
	if diff := cmp.Diff(got.Secret, secretDefaults, cmpopts.IgnoreFields(secret.Config{}, "MaxViews", "MaxExpiry")); diff != "" {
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
			name: "text only needs no blob backend",
			env:  map[string]string{"SEALBOX_MAX_FILES": "0"},
			check: func(t *testing.T, bc BlobConfig) {
				if bc.Backend != "" {
					t.Errorf("Backend = %q, want disabled", bc.Backend)
				}
				if bc.JanitorInterval != 0 {
					t.Errorf("JanitorInterval = %v, want 0", bc.JanitorInterval)
				}
			},
		},
		{
			name: "text only keeps a configured blob backend",
			env:  map[string]string{"SEALBOX_MAX_FILES": "0", "SEALBOX_BLOB_DIR": writableDir},
			check: func(t *testing.T, bc BlobConfig) {
				if bc.Backend != "fs" || bc.Dir != writableDir {
					t.Errorf("Blob config = %+v, want fs at %q", bc, writableDir)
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

// TestLoadS3UseSSL covers SEALBOX_S3_USE_SSL: it accepts the same boolean
// spellings Load accepts everywhere else, keeps the default (true) when unset
// and stops startup on anything else instead of silently meaning true.
func TestLoadS3UseSSL(t *testing.T) {
	tests := []struct {
		name    string
		value   string
		set     bool
		want    bool
		wantErr bool
	}{
		{name: "unset keeps the default true", want: true},
		{name: "empty value keeps the default true", value: "", set: true, want: true},
		{name: "1 is true", value: "1", set: true, want: true},
		{name: "true is true", value: "true", set: true, want: true},
		{name: "TRUE is true", value: "TRUE", set: true, want: true},
		{name: "yes is true", value: "yes", set: true, want: true},
		{name: "on is true", value: "on", set: true, want: true},
		{name: "0 is false", value: "0", set: true, want: false},
		{name: "false is false", value: "false", set: true, want: false},
		{name: "FALSE is false", value: "FALSE", set: true, want: false},
		{name: "no is false", value: "no", set: true, want: false},
		{name: "off is false", value: "off", set: true, want: false},
		{name: "a typo is rejected", value: "flase", set: true, wantErr: true},
		{name: "a number other than 0 and 1 is rejected", value: "2", set: true, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := map[string]string{"SEALBOX_DEV": "true"}
			if tt.set {
				e["SEALBOX_S3_USE_SSL"] = tt.value
			}
			got, err := Load(env(e))
			if tt.wantErr {
				if err == nil {
					t.Fatalf("Load() with SEALBOX_S3_USE_SSL=%q: error = nil, want an error", tt.value)
				}
				if !strings.Contains(err.Error(), "SEALBOX_S3_USE_SSL") {
					t.Errorf("Load() error = %q, want it to name SEALBOX_S3_USE_SSL", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("Load() error = %v", err)
			}
			if got.Blob.S3.UseSSL != tt.want {
				t.Errorf("UseSSL = %v, want %v", got.Blob.S3.UseSSL, tt.want)
			}
		})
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
		GitHubURL:        "https://github.com",
		GitHubAPIURL:     "https://api.github.com",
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
		GitHubURL:          "https://github.com",
		GitHubAPIURL:       "https://api.github.com",
		GitHubOrgs:         "acme",
		PublicURL:          "https://sealbox.example.com",
		SessionKey:         bytes.Repeat([]byte("k"), 32),
		SessionTTL:         DefaultSessionTTL,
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
			name: "oidc issuer http is valid in dev",
			env:  map[string]string{"SEALBOX_DEV": "true", "SEALBOX_AUTH": "oidc", "SEALBOX_OIDC_ISSUER": "http://id.example.com", "SEALBOX_OIDC_CLIENT_ID": "id", "SEALBOX_OIDC_CLIENT_SECRET": "s", "SEALBOX_PUBLIC_URL": "http://sb.example.com", "SEALBOX_SESSION_KEY": sessionKey},
			want: AuthConfig{AuthMode: "oidc", OIDCIssuer: "http://id.example.com", OIDCClientID: "id", OIDCClientSecret: "s", OIDCScopes: DefaultOIDCScopes, PublicURL: "http://sb.example.com", SessionKey: bytes.Repeat([]byte("k"), 32), SessionTTL: DefaultSessionTTL, GitHubURL: "https://github.com", GitHubAPIURL: "https://api.github.com"},
		},
		{
			name:    "oidc issuer http without dev is invalid",
			env:     map[string]string{"SEALBOX_DEV": "false", "SEALBOX_AUTH": "oidc", "SEALBOX_OIDC_ISSUER": "http://id.example.com", "SEALBOX_OIDC_CLIENT_ID": "id", "SEALBOX_OIDC_CLIENT_SECRET": "s", "SEALBOX_PUBLIC_URL": "http://sb.example.com", "SEALBOX_SESSION_KEY": sessionKey},
			wantErr: true,
		},
		{
			name: "public url http is valid in dev",
			env:  map[string]string{"SEALBOX_DEV": "true", "SEALBOX_AUTH": "oidc", "SEALBOX_OIDC_ISSUER": "http://id.example.com", "SEALBOX_OIDC_CLIENT_ID": "id", "SEALBOX_OIDC_CLIENT_SECRET": "s", "SEALBOX_PUBLIC_URL": "http://sb.example.com", "SEALBOX_SESSION_KEY": sessionKey},
			want: AuthConfig{AuthMode: "oidc", OIDCIssuer: "http://id.example.com", OIDCClientID: "id", OIDCClientSecret: "s", OIDCScopes: DefaultOIDCScopes, PublicURL: "http://sb.example.com", SessionKey: bytes.Repeat([]byte("k"), 32), SessionTTL: DefaultSessionTTL, GitHubURL: "https://github.com", GitHubAPIURL: "https://api.github.com"},
		},
		{
			name:    "public url http without dev is invalid",
			env:     map[string]string{"SEALBOX_DEV": "false", "SEALBOX_AUTH": "oidc", "SEALBOX_OIDC_ISSUER": "https://id.example.com", "SEALBOX_OIDC_CLIENT_ID": "id", "SEALBOX_OIDC_CLIENT_SECRET": "s", "SEALBOX_PUBLIC_URL": "http://sb.example.com", "SEALBOX_SESSION_KEY": sessionKey},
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
		{
			name: "github base URLs https override in dev",
			env:  map[string]string{"SEALBOX_DEV": "true", "SEALBOX_AUTH": "github", "SEALBOX_GITHUB_CLIENT_ID": "gh-id", "SEALBOX_GITHUB_CLIENT_SECRET": "gh-secret", "SEALBOX_GITHUB_ORGS": "acme", "SEALBOX_GITHUB_URL": "https://gh.example.com", "SEALBOX_GITHUB_API_URL": "https://api.gh.example.com", "SEALBOX_PUBLIC_URL": "https://sealbox.example.com", "SEALBOX_SESSION_KEY": sessionKey},
			want: func() AuthConfig {
				a := wantGitHub
				a.GitHubURL = "https://gh.example.com"
				a.GitHubAPIURL = "https://api.gh.example.com"
				return a
			}(),
		},
		{
			name: "github base URLs drop a trailing slash",
			env:  map[string]string{"SEALBOX_DEV": "true", "SEALBOX_AUTH": "github", "SEALBOX_GITHUB_CLIENT_ID": "gh-id", "SEALBOX_GITHUB_CLIENT_SECRET": "gh-secret", "SEALBOX_GITHUB_ORGS": "acme", "SEALBOX_GITHUB_URL": "https://gh.example.com/", "SEALBOX_GITHUB_API_URL": "https://api.gh.example.com/", "SEALBOX_PUBLIC_URL": "https://sealbox.example.com", "SEALBOX_SESSION_KEY": sessionKey},
			want: func() AuthConfig {
				a := wantGitHub
				a.GitHubURL = "https://gh.example.com"
				a.GitHubAPIURL = "https://api.gh.example.com"
				return a
			}(),
		},
		{
			name: "github base URLs http accepted in dev",
			env:  map[string]string{"SEALBOX_DEV": "true", "SEALBOX_AUTH": "github", "SEALBOX_GITHUB_CLIENT_ID": "gh-id", "SEALBOX_GITHUB_CLIENT_SECRET": "gh-secret", "SEALBOX_GITHUB_ORGS": "acme", "SEALBOX_GITHUB_URL": "http://127.0.0.1:18094", "SEALBOX_GITHUB_API_URL": "http://127.0.0.1:18094", "SEALBOX_PUBLIC_URL": "http://127.0.0.1:18095", "SEALBOX_SESSION_KEY": sessionKey},
			want: func() AuthConfig {
				a := wantGitHub
				a.GitHubURL = "http://127.0.0.1:18094"
				a.GitHubAPIURL = "http://127.0.0.1:18094"
				a.PublicURL = "http://127.0.0.1:18095"
				return a
			}(),
		},
		{
			name:    "github base URL override without dev is invalid",
			env:     map[string]string{"SEALBOX_AUTH": "github", "SEALBOX_GITHUB_CLIENT_ID": "gh-id", "SEALBOX_GITHUB_CLIENT_SECRET": "gh-secret", "SEALBOX_GITHUB_ORGS": "acme", "SEALBOX_GITHUB_URL": "https://gh.example.com", "SEALBOX_PUBLIC_URL": "https://sb.example.com", "SEALBOX_SESSION_KEY": sessionKey},
			wantErr: true,
		},
		{
			name:    "github API URL override without dev is invalid",
			env:     map[string]string{"SEALBOX_AUTH": "github", "SEALBOX_GITHUB_CLIENT_ID": "gh-id", "SEALBOX_GITHUB_CLIENT_SECRET": "gh-secret", "SEALBOX_GITHUB_ORGS": "acme", "SEALBOX_GITHUB_API_URL": "https://api.gh.example.com", "SEALBOX_PUBLIC_URL": "https://sb.example.com", "SEALBOX_SESSION_KEY": sessionKey},
			wantErr: true,
		},
		{
			name:    "github base URL without a host is invalid",
			env:     map[string]string{"SEALBOX_DEV": "true", "SEALBOX_AUTH": "github", "SEALBOX_GITHUB_CLIENT_ID": "gh-id", "SEALBOX_GITHUB_CLIENT_SECRET": "gh-secret", "SEALBOX_GITHUB_ORGS": "acme", "SEALBOX_GITHUB_URL": "not a url", "SEALBOX_PUBLIC_URL": "https://sb.example.com", "SEALBOX_SESSION_KEY": sessionKey},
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

// TestLoadAudit covers the audit log settings (§10): the mode, the file that
// accompanies the file mode and the opt-in client IP.
func TestLoadAudit(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "audit.log")

	tests := []struct {
		name    string
		env     map[string]string
		want    audit.Config
		wantErr bool
	}{
		{
			name: "off by default",
			env:  map[string]string{},
			want: audit.Config{Mode: "off"},
		},
		{
			name: "stdout",
			env:  map[string]string{"SEALBOX_AUDIT": "stdout"},
			want: audit.Config{Mode: "stdout"},
		},
		{
			name: "stdout with the IP opt-in",
			env:  map[string]string{"SEALBOX_AUDIT": "stdout", "SEALBOX_AUDIT_IP": "true"},
			want: audit.Config{Mode: "stdout", RecordIP: true},
		},
		{
			name: "file",
			env:  map[string]string{"SEALBOX_AUDIT": "file", "SEALBOX_AUDIT_FILE": logPath},
			want: audit.Config{Mode: "file", File: logPath},
		},
		{
			name:    "unknown mode",
			env:     map[string]string{"SEALBOX_AUDIT": "syslog"},
			wantErr: true,
		},
		{
			name:    "file mode without a path",
			env:     map[string]string{"SEALBOX_AUDIT": "file"},
			wantErr: true,
		},
		{
			name:    "a path without the file mode",
			env:     map[string]string{"SEALBOX_AUDIT_FILE": logPath},
			wantErr: true,
		},
		{
			name:    "a relative path",
			env:     map[string]string{"SEALBOX_AUDIT": "file", "SEALBOX_AUDIT_FILE": "audit.log"},
			wantErr: true,
		},
		{
			name:    "an unwritable directory",
			env:     map[string]string{"SEALBOX_AUDIT": "file", "SEALBOX_AUDIT_FILE": filepath.Join(dir, "missing", "audit.log")},
			wantErr: true,
		},
		{
			name:    "IP is not a boolean",
			env:     map[string]string{"SEALBOX_AUDIT": "stdout", "SEALBOX_AUDIT_IP": "sometimes"},
			wantErr: true,
		},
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
			if err == nil && cfg.Audit != tt.want {
				t.Errorf("Audit = %+v, want %+v", cfg.Audit, tt.want)
			}
		})
	}
}

// TestLoadAuditFileIsCreatedPrivate checks the log file the file mode creates
// is readable by the sealbox user only: it records who created which secret.
func TestLoadAuditFileIsCreatedPrivate(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "audit.log")
	if _, err := Load(env(map[string]string{"SEALBOX_DEV": "true", "SEALBOX_AUDIT": "file", "SEALBOX_AUDIT_FILE": logPath})); err != nil {
		t.Fatalf("Load: %v", err)
	}
	fi, err := os.Stat(logPath)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if perm := fi.Mode().Perm(); perm != 0o600 {
		t.Errorf("mode = %o, want 600", perm)
	}
}

// TestLoadNetworks covers SEALBOX_CREATE_ALLOWED_CIDRS and
// SEALBOX_RATELIMIT_EXEMPT_CIDRS: comma-separated CIDRs, IPv4 and IPv6, a
// bare address read as /32 or /128, masking of a non-canonical CIDR, and an
// error that names the variable for anything else (spec §5, §9).
func TestLoadNetworks(t *testing.T) {
	tests := []struct {
		name       string
		env        map[string]string
		wantCreate []string
		wantExempt []string
		isErr      bool
	}{
		{
			name: "absent means no restriction",
			env:  map[string]string{},
		},
		{
			name: "empty strings mean no restriction",
			env: map[string]string{
				"SEALBOX_CREATE_ALLOWED_CIDRS":   "",
				"SEALBOX_RATELIMIT_EXEMPT_CIDRS": " , ",
			},
		},
		{
			name: "IPv4 and IPv6 CIDRs",
			env: map[string]string{
				"SEALBOX_CREATE_ALLOWED_CIDRS":   "10.0.0.0/8, 2001:db8:1::/48",
				"SEALBOX_RATELIMIT_EXEMPT_CIDRS": "192.168.0.0/16",
			},
			wantCreate: []string{"10.0.0.0/8", "2001:db8:1::/48"},
			wantExempt: []string{"192.168.0.0/16"},
		},
		{
			name: "bare addresses become a single-address prefix",
			env: map[string]string{
				"SEALBOX_CREATE_ALLOWED_CIDRS":   "203.0.113.7,2001:db8::5",
				"SEALBOX_RATELIMIT_EXEMPT_CIDRS": "198.51.100.9",
			},
			wantCreate: []string{"203.0.113.7/32", "2001:db8::5/128"},
			wantExempt: []string{"198.51.100.9/32"},
		},
		{
			name:       "a non-canonical CIDR is masked",
			env:        map[string]string{"SEALBOX_CREATE_ALLOWED_CIDRS": "10.1.2.3/8"},
			wantCreate: []string{"10.0.0.0/8"},
		},
		{
			name:  "invalid creation CIDR",
			env:   map[string]string{"SEALBOX_CREATE_ALLOWED_CIDRS": "10.0.0.0/8,office"},
			isErr: true,
		},
		{
			name:  "invalid exemption CIDR",
			env:   map[string]string{"SEALBOX_RATELIMIT_EXEMPT_CIDRS": "10.0.0.0/33"},
			isErr: true,
		},
		{
			name:  "prefix out of range",
			env:   map[string]string{"SEALBOX_CREATE_ALLOWED_CIDRS": "2001:db8::/129"},
			isErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := map[string]string{"SEALBOX_DEV": "true"}
			for k, v := range tt.env {
				e[k] = v
			}
			cfg, err := Load(env(e))
			if (err != nil) != tt.isErr {
				t.Fatalf("err = %v, want error %v", err, tt.isErr)
			}
			if tt.isErr {
				if err != nil && !strings.Contains(err.Error(), "SEALBOX_") {
					t.Errorf("error %q does not name the variable", err)
				}
				return
			}
			if diff := cmp.Diff(tt.wantCreate, prefixStrings(cfg.Networks.CreateAllowed)); diff != "" {
				t.Errorf("CreateAllowed mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(tt.wantExempt, prefixStrings(cfg.RateLimit.RateLimitExempt)); diff != "" {
				t.Errorf("RateLimitExempt mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestTrustedProxiesAcceptBareIPs checks the parser all three network lists
// share: a bare address is a /32 or /128, exactly as in the new variables.
func TestTrustedProxiesAcceptBareIPs(t *testing.T) {
	cfg, err := Load(env(map[string]string{"SEALBOX_DEV": "true", "SEALBOX_TRUSTED_PROXIES": "192.0.2.10,2001:db8::/32"}))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	want := []string{"192.0.2.10/32", "2001:db8::/32"}
	if diff := cmp.Diff(want, prefixStrings(cfg.RateLimit.TrustedProxies)); diff != "" {
		t.Errorf("TrustedProxies mismatch (-want +got):\n%s", diff)
	}
}

// prefixStrings renders prefixes for a comparison that netip compares as text.
func prefixStrings(prefixes []netip.Prefix) []string {
	if len(prefixes) == 0 {
		return nil
	}
	out := make([]string, len(prefixes))
	for i, p := range prefixes {
		out[i] = p.String()
	}
	return out
}

// TestLoadValkeyAllowEviction covers the override of the startup eviction
// check: it is off by default, accepts the usual boolean spellings and rejects
// anything else, so a typo never silently accepts eviction.
func TestLoadValkeyAllowEviction(t *testing.T) {
	tests := []struct {
		name    string
		value   string
		want    bool
		wantErr bool
	}{
		{name: "absent is false"},
		{name: "true", value: "true", want: true},
		{name: "one", value: "1", want: true},
		{name: "on", value: "ON", want: true},
		{name: "false", value: "false", want: false},
		{name: "off", value: "off", want: false},
		{name: "typo", value: "yes please", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := map[string]string{"SEALBOX_DEV": "true"}
			if tt.value != "" {
				e["SEALBOX_VALKEY_ALLOW_EVICTION"] = tt.value
			}
			cfg, err := Load(env(e))
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, want error %v", err, tt.wantErr)
			}
			if err != nil {
				if !strings.Contains(err.Error(), "SEALBOX_VALKEY_ALLOW_EVICTION") {
					t.Errorf("error %q does not name the variable", err)
				}
				return
			}
			if cfg.ValkeyAllowEviction != tt.want {
				t.Errorf("ValkeyAllowEviction = %v, want %v", cfg.ValkeyAllowEviction, tt.want)
			}
		})
	}
}

// TestMaxFileBytesHardMaxIsDeclarable pins the hard max of
// SEALBOX_MAX_FILE_BYTES to the largest file length whose declared padded
// size suite1.BlobSize accepts. One byte more rounds the Padmé bucket past
// the padding bound: BlobSize answers an error, the API ends up with an upper
// bound of zero and every file declaration is refused, while the server
// started fine. A max the server accepts but cannot use is the failure this
// test prevents.
func TestMaxFileBytesHardMaxIsDeclarable(t *testing.T) {
	maxLen := int64(1<<30 - 1)
	if _, err := suite1.BlobSize(maxLen); err != nil {
		t.Fatalf("BlobSize(%d) fails: %v", maxLen, err)
	}
	if _, err := suite1.BlobSize(maxLen + 1); err == nil {
		t.Fatalf("BlobSize(%d) succeeds: the hard max can go one byte higher than %d", maxLen+1, maxLen)
	}

	cfg, err := Load(env(map[string]string{
		"SEALBOX_DEV":            "true",
		"SEALBOX_MAX_FILE_BYTES": strconv.FormatInt(maxLen, 10),
	}))
	if err != nil {
		t.Fatalf("the hard max %d is rejected: %v", maxLen, err)
	}
	if cfg.Secret.MaxFileBytes != maxLen {
		t.Errorf("MaxFileBytes = %d, want %d", cfg.Secret.MaxFileBytes, maxLen)
	}

	if _, err := Load(env(map[string]string{
		"SEALBOX_DEV":            "true",
		"SEALBOX_MAX_FILE_BYTES": strconv.FormatInt(maxLen+1, 10),
	})); err == nil {
		t.Errorf("%d is accepted, but BlobSize cannot turn it into a declared size", maxLen+1)
	}
}
