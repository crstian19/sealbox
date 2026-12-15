package client

import (
	"math"
	"strconv"
	"strings"
	"time"
)

// ParseDuration parses the duration syntax of the expiry and ttl surfaces: a
// Go duration such as 24h or 48h30m, or a whole number of days such as 3d or
// 7d. The two do not mix (1d12h is refused), and negative, zero and overflowing
// values are refused. Empty is not a duration: callers treat it as the server
// default before they call this.
func ParseDuration(s string) (time.Duration, error) {
	if s == "" {
		return 0, durationError(s)
	}
	if digits, ok := strings.CutSuffix(s, "d"); ok {
		if digits == "" || strings.IndexFunc(digits, func(r rune) bool { return r < '0' || r > '9' }) >= 0 {
			return 0, durationError(s)
		}
		days, err := strconv.ParseInt(digits, 10, 64)
		if err != nil || days <= 0 {
			return 0, durationError(s)
		}
		const day = 24 * time.Hour
		if days > math.MaxInt64/int64(day) {
			return 0, durationError(s)
		}
		return time.Duration(days) * day, nil
	}
	d, err := time.ParseDuration(s)
	if err != nil || d <= 0 {
		return 0, durationError(s)
	}
	return d, nil
}

// durationError is the usage error of a duration the parser refuses.
func durationError(s string) error {
	return Usagef("%q is not a duration: use whole days such as 3d or a Go duration such as 24h", s)
}
