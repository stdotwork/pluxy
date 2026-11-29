package sdk

import (
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// MaxRetryAfter is the longest wait RetryAfter reports: 366 days, so a yearly quota reset still
// reads as itself. A longer value, whether the upstream sent it as seconds or as a date, is
// reported as this.
const MaxRetryAfter = 366 * 24 * time.Hour

// RetryAfter reads a Retry-After header value as milliseconds from now: a number of seconds,
// whole or fractional, or an HTTP date (measured against now), ignoring surrounding spaces in
// both forms. A fraction of a millisecond counts as a whole one, so the wait is never short. The
// result is at most MaxRetryAfter in milliseconds. It returns 0 for an empty, malformed, negative
// or non-finite value, and for a date that is not after now.
func RetryAfter(value string, now time.Time) int64 {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0
	}
	maxMS := MaxRetryAfter.Milliseconds()
	if secs, err := strconv.ParseFloat(value, 64); err == nil {
		if math.IsNaN(secs) || math.IsInf(secs, 0) || secs <= 0 {
			return 0
		}
		if ms := math.Ceil(secs * 1000); ms < float64(maxMS) {
			return int64(ms)
		}
		return maxMS
	}
	if t, err := http.ParseTime(value); err == nil {
		if d := t.Sub(now); d > 0 {
			return min(d.Milliseconds(), maxMS)
		}
	}
	return 0
}
