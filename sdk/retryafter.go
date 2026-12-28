package sdk

import (
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/sdk/llm"
)

// MaxRetryAfter is the longest wait RetryAfter reports: 366 days, so a yearly quota reset still
// reads as itself. A longer value, whether the upstream sent it as seconds or as a date, is
// reported as this.
const MaxRetryAfter = 366 * 24 * time.Hour

type rateLimitResetPair struct {
	remaining string
	reset     string
	parse     func(string, time.Time) int64
}

var rateLimitResetPairs = []rateLimitResetPair{
	{"X-Ratelimit-Remaining-Requests", "X-Ratelimit-Reset-Requests", parseResetDuration},
	{"X-Ratelimit-Remaining-Tokens", "X-Ratelimit-Reset-Tokens", parseResetDuration},
	{"X-Ratelimit-Remaining-Project-Tokens", "X-Ratelimit-Reset-Project-Tokens", parseResetDuration},
	{"Anthropic-Ratelimit-Requests-Remaining", "Anthropic-Ratelimit-Requests-Reset", parseResetTime},
	{"Anthropic-Ratelimit-Tokens-Remaining", "Anthropic-Ratelimit-Tokens-Reset", parseResetTime},
	{"Anthropic-Ratelimit-Input-Tokens-Remaining", "Anthropic-Ratelimit-Input-Tokens-Reset", parseResetTime},
	{"Anthropic-Ratelimit-Output-Tokens-Remaining", "Anthropic-Ratelimit-Output-Tokens-Reset", parseResetTime},
	{"Anthropic-Priority-Input-Tokens-Remaining", "Anthropic-Priority-Input-Tokens-Reset", parseResetTime},
	{"Anthropic-Priority-Output-Tokens-Remaining", "Anthropic-Priority-Output-Tokens-Reset", parseResetTime},
	{"Anthropic-Fast-Input-Tokens-Remaining", "Anthropic-Fast-Input-Tokens-Reset", parseResetTime},
	{"Anthropic-Fast-Output-Tokens-Remaining", "Anthropic-Fast-Output-Tokens-Reset", parseResetTime},
}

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
			return (min(d, MaxRetryAfter) + time.Millisecond - 1).Milliseconds()
		}
	}
	return 0
}

// RateLimitRetryAfter reads the wait in milliseconds for a 429 reply: Retry-After when it is usable,
// otherwise, only for the code llm.CodeRateLimit, RateLimitReset. A used-up quota or a billing
// refusal keeps to Retry-After, since the reset headers describe the per-minute limits.
func RateLimitRetryAfter(code string, header http.Header, now time.Time) int64 {
	if len(header) == 0 {
		return 0
	}
	if ms := RetryAfter(header.Get("Retry-After"), now); ms > 0 {
		return ms
	}
	if code != llm.CodeRateLimit {
		return 0
	}
	return RateLimitReset(header, now)
}

// RateLimitReset reads the wait in milliseconds from documented provider rate-limit reset headers:
// OpenAI's x-ratelimit-reset-* Go durations and Anthropic's anthropic-*-reset RFC 3339 timestamps
// (measured against now). A reset says when its limit is fully replenished, so it is an upper
// bound on the wait and counts only for a limit whose paired remaining header is 0; it returns the
// latest valid reset among those exhausted limits, and 0 when none is exhausted. Unparseable,
// non-positive or past-MaxRetryAfter values are ignored, and fractions of a millisecond count as a
// whole one.
func RateLimitReset(header http.Header, now time.Time) int64 {
	if len(header) == 0 {
		return 0
	}
	var wait int64
	for _, p := range rateLimitResetPairs {
		if strings.TrimSpace(header.Get(p.remaining)) != "0" {
			continue
		}
		wait = max(wait, p.parse(header.Get(p.reset), now))
	}
	return wait
}

func parseResetDuration(value string, _ time.Time) int64 {
	value = strings.TrimSpace(value)
	if value == "" || len(value) > llm.MaxRateLimitHeaderValue {
		return 0
	}
	d, err := time.ParseDuration(value)
	if err != nil || d <= 0 || d > MaxRetryAfter {
		return 0
	}
	return int64((d + time.Millisecond - 1) / time.Millisecond)
}

func parseResetTime(value string, now time.Time) int64 {
	value = strings.TrimSpace(value)
	if value == "" || len(value) > llm.MaxRateLimitHeaderValue {
		return 0
	}
	t, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return 0
	}
	d := t.Sub(now)
	if d <= 0 || d > MaxRetryAfter {
		return 0
	}
	return int64((d + time.Millisecond - 1) / time.Millisecond)
}
