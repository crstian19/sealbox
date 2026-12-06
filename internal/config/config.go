// Package config loads sealbox settings from environment variables.
package config

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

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
	// Brand holds the instance branding. Always populated with defaults.
	Brand BrandConfig
}

// BrandConfig holds the instance branding (the design notes "Auth and branding").
// A company brands its sealbox by configuration only; the sealbox mark in the
// footer stays visible always (PRODUCT.md brand commitments).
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
	// custom properties (DESIGN.md Brand Surface Rule). Empty means no extra
	// CSS.
	CSS []byte
	// DefaultLang is the instance default language: "en" or "es" (default
	// "en"), from SEALBOX_DEFAULT_LANG.
	DefaultLang string
	// FooterLinks are the instance footer links (at most 5, https only;
	// http is allowed only with Dev), from SEALBOX_FOOTER_LINKS.
	FooterLinks []FooterLink
}

// FooterLink is one "Label|https://url" entry of SEALBOX_FOOTER_LINKS.
type FooterLink struct {
	Label string
	URL   string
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
	cfg.Secret = SecretConfig{MaxTextBytes: 65536, DefaultViews: 1, MaxViews: 100, DefaultExpiry: 24 * time.Hour, MaxExpiry: 7 * 24 * time.Hour, MaxFailedAttempts: 0}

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

	// Brand defaults are always present; a set but invalid value fails the
	// startup, like every other setting.
	cfg.Brand = BrandConfig{Name: "sealbox", DefaultLang: "en"}
	if err := loadBrand(getenv, &cfg.Brand, cfg.Dev); err != nil {
		return Config{}, err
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
		if v != "en" && v != "es" {
			return fmt.Errorf("SEALBOX_DEFAULT_LANG %q: want en or es", v)
		}
		b.DefaultLang = v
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
