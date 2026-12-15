package client

import (
	"testing"
	"time"
)

// TestParseDuration pins the one duration parser both surfaces share: Go
// durations and whole days, with mixed, negative, zero and overflowing values
// refused as usage errors.
func TestParseDuration(t *testing.T) {
	const day = 24 * time.Hour
	tests := []struct {
		name    string
		in      string
		want    time.Duration
		wantErr bool
	}{
		{"seconds", "30s", 30 * time.Second, false},
		{"minutes", "30m", 30 * time.Minute, false},
		{"hours", "24h", 24 * time.Hour, false},
		{"compound Go duration", "48h30m", 48*time.Hour + 30*time.Minute, false},
		{"one day", "1d", day, false},
		{"three days", "3d", 3 * day, false},
		{"seven days", "7d", 7 * day, false},
		{"largest whole days", "106751d", 106751 * day, false},

		{"empty", "", 0, true},
		{"zero", "0", 0, true},
		{"zero seconds", "0s", 0, true},
		{"zero days", "0d", 0, true},
		{"negative Go duration", "-1h", 0, true},
		{"negative days", "-1d", 0, true},
		{"signed days", "+3d", 0, true},
		{"mixed days and hours", "1d12h", 0, true},
		{"mixed hours and days", "12h1d", 0, true},
		{"fractional days", "1.5d", 0, true},
		{"two day suffixes", "3d4d", 0, true},
		{"bare day suffix", "d", 0, true},
		{"upper case day suffix", "3D", 0, true},
		{"leading space", " 3d", 0, true},
		{"trailing space", "3d ", 0, true},
		{"word", "not a duration", 0, true},
		{"day overflow", "99999999999999999999d", 0, true},
		{"days beyond duration range", "106752d", 0, true},
		{"Go duration overflow", "2562048h", 0, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseDuration(tt.in)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("ParseDuration(%q) = %v, want an error", tt.in, got)
				}
				if code, exit := Classify(err); code != CodeUsage || exit != ExitUsage {
					t.Fatalf("classify(%v) = %s/%d, want %s/%d", err, code, exit, CodeUsage, ExitUsage)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseDuration(%q): %v", tt.in, err)
			}
			if got != tt.want {
				t.Fatalf("ParseDuration(%q) = %v, want %v", tt.in, got, tt.want)
			}
		})
	}
}
