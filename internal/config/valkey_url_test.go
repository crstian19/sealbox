package config

import (
	"strings"
	"testing"
)

// TestValkeyURLErrorHidesTheURL asserts that a rejected SEALBOX_VALKEY_URL
// never appears in the error, which main logs: the URL can carry a password.
func TestValkeyURLErrorHidesTheURL(t *testing.T) {
	const secret = "s3cret-Pa55" //nolint:gosec // test fixture, not a real credential
	tests := []struct {
		name string
		url  string
	}{
		{"bad percent escape", "redis://user:" + secret + "@valkey:6379/%zz"},
		{"bad port", "redis://user:" + secret + "@valkey:port/0"},
		{"bad database", "redis://user:" + secret + "@valkey:6379/abc"},
		{"unknown scheme", "http://user:" + secret + "@valkey:6379/0"},
		{"control character", "redis://user:" + secret + "@valk\x7fey:6379/0"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Load(env(map[string]string{"SEALBOX_VALKEY_URL": tt.url}))
			if err == nil {
				t.Fatal("Load accepted a malformed URL")
			}
			if strings.Contains(err.Error(), secret) {
				t.Fatalf("error leaks the password: %v", err)
			}
		})
	}
}

// FuzzValkeyURLErrorHidesThePassword asserts the same for any password and
// any malformed tail: the error text never contains the password.
func FuzzValkeyURLErrorHidesThePassword(f *testing.F) {
	f.Add("s3cret-Pa55", "/%zz")
	f.Add("hunter22", ":port/0")
	f.Add("p%40ss", "/abc")
	f.Fuzz(func(t *testing.T, password, tail string) {
		if len(password) < 6 {
			t.Skip("short passwords can match other text by chance")
		}
		url := "redis://user:" + password + "@valkey" + tail
		_, err := Load(env(map[string]string{"SEALBOX_VALKEY_URL": url}))
		if err != nil && strings.Contains(err.Error(), password) {
			t.Fatalf("error leaks the password %q: %v", password, err)
		}
	})
}
