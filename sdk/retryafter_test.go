package sdk

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/sdk/llm"
)

func TestRetryAfter(t *testing.T) {
	now := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	date := func(d time.Duration) string { return now.Add(d).Format(http.TimeFormat) }
	for _, tc := range []struct {
		name  string
		value string
		want  int64
	}{
		{"empty", "", 0},
		{"seconds", "20", 20000},
		{"zero seconds", "0", 0},
		{"one second", "1", 1000},
		{"plus sign", "+5", 5000},
		{"leading zeros", "007", 7000},
		{"seconds with spaces", " 12 ", 12000},
		{"negative seconds", "-5", 0},
		{"fractional seconds", "1.5", 1500},
		{"fraction of a millisecond rounds up", "0.0005", 1},
		{"zero fractional seconds", "0.0", 0},
		{"negative fractional seconds", "-0.5", 0},
		{"not a number", "NaN", 0},
		{"infinity", "Inf", 0},
		{"just over the cap", "31622401", 31622400000},
		{"seconds that overflow milliseconds", "9223372036854776", 31622400000},
		{"seconds past int64", "99999999999999999999", 31622400000},
		{"fractional seconds past the cap", "1e12", 31622400000},
		{"HTTP date past the cap", date(400 * 24 * time.Hour), 31622400000},
		{"HTTP date far in the future", "Fri, 31 Dec 9999 23:59:59 GMT", 31622400000},
		{"a week of seconds", "604800", 604800000},
		{"a month of seconds", "2592000", 2592000000},
		{"a year of seconds", "31622400", 31622400000},
		{"text", "soon", 0},
		{"spaces only", "   ", 0},
		{"HTTP date ahead", date(90 * time.Second), 90000},
		{"HTTP date a day ahead", date(24 * time.Hour), 86400000},
		{"HTTP date at now", date(0), 0},
		{"HTTP date in the past", date(-time.Minute), 0},
		{"HTTP date with spaces", " " + date(time.Minute) + " ", 60000},
		{"HTTP date with leading whitespace", "\t " + date(90*time.Second), 90000},
		{"HTTP date in the past with spaces", " " + date(-time.Minute) + " ", 0},
		{"RFC 850 date ahead", now.Add(time.Minute).Format(time.RFC850), 60000},
		{"ANSI C date ahead", now.Add(time.Minute).Format(time.ANSIC), 60000},
		{"RFC 3339 is not an HTTP date", now.Add(time.Minute).Format(time.RFC3339), 0},
	} {
		if got := RetryAfter(tc.value, now); got != tc.want {
			t.Errorf("%s: RetryAfter(%q) = %d, want %d", tc.name, tc.value, got, tc.want)
		}
	}
	for _, tc := range []struct {
		left time.Duration
		want int64
	}{
		{500 * time.Microsecond, 1},
		{1500 * time.Microsecond, 2},
		{9500 * time.Millisecond, 9500},
	} {
		if got := RetryAfter(date(0), now.Add(-tc.left)); got != tc.want {
			t.Errorf("HTTP date %s ahead = %d, want %d", tc.left, got, tc.want)
		}
	}
}

func headerOf(kv ...string) http.Header {
	h := http.Header{}
	for i := 0; i < len(kv); i += 2 {
		h.Set(kv[i], kv[i+1])
	}
	return h
}

func TestRateLimitReset(t *testing.T) {
	now := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	rfc3339 := func(d time.Duration) string { return now.Add(d).Format(time.RFC3339) }
	for _, tc := range []struct {
		name   string
		header http.Header
		want   int64
	}{
		{"nil header", nil, 0},
		{"empty header", http.Header{}, 0},
		{"exhausted tokens uses token reset", headerOf(
			"x-ratelimit-remaining-requests", "59", "x-ratelimit-reset-requests", "1s",
			"x-ratelimit-remaining-tokens", "0", "x-ratelimit-reset-tokens", "20s",
		), 20_000},
		{"exhausted requests uses request reset even when tokens is later", headerOf(
			"x-ratelimit-remaining-requests", "0", "x-ratelimit-reset-requests", "1s",
			"x-ratelimit-remaining-tokens", "149984", "x-ratelimit-reset-tokens", "6m0s",
		), 1_000},
		{"exhausted project tokens uses project token reset", headerOf(
			"x-ratelimit-remaining-requests", "59", "x-ratelimit-reset-requests", "1s",
			"x-ratelimit-remaining-tokens", "140000", "x-ratelimit-reset-tokens", "5s",
			"x-ratelimit-remaining-project-tokens", "0", "x-ratelimit-reset-project-tokens", "3s",
		), 3_000},
		{"both exhausted uses later reset", headerOf(
			"x-ratelimit-remaining-requests", "0", "x-ratelimit-reset-requests", "1s",
			"x-ratelimit-remaining-tokens", "0", "x-ratelimit-reset-tokens", "6m0s",
		), 360_000},
		{"trimmed zero remaining matches", headerOf(
			"x-ratelimit-remaining-tokens", " 0 ", "x-ratelimit-reset-tokens", " 20s ",
			"x-ratelimit-remaining-requests", "5", "x-ratelimit-reset-requests", "1m",
		), 20_000},
		{"nothing exhausted gives no wait", headerOf(
			"x-ratelimit-remaining-requests", "59", "x-ratelimit-reset-requests", "1s",
			"x-ratelimit-remaining-tokens", "500", "x-ratelimit-reset-tokens", "6m0s",
		), 0},
		{"reset headers without remaining give no wait", headerOf(
			"x-ratelimit-reset-requests", "20ms", "x-ratelimit-reset-tokens", "0.5s",
		), 0},
		{"remaining -1 is not exhausted", headerOf(
			"x-ratelimit-remaining-requests", "-1", "x-ratelimit-reset-requests", "1s",
		), 0},
		{"compound duration 1h2m3.4s", headerOf("x-ratelimit-remaining-tokens", "0", "x-ratelimit-reset-tokens", "1h2m3.4s"), 3_723_400},
		{"millisecond duration 20ms", headerOf("x-ratelimit-remaining-requests", "0", "x-ratelimit-reset-requests", "20ms"), 20},
		{"sub-millisecond rounds up to 1ms", headerOf("x-ratelimit-remaining-requests", "0", "x-ratelimit-reset-requests", "500us"), 1},
		{"fractional millisecond rounds up", headerOf("x-ratelimit-remaining-requests", "0", "x-ratelimit-reset-requests", "1.2ms"), 2},
		{"exhausted with unparseable reset ignores the others", headerOf(
			"x-ratelimit-remaining-tokens", "0", "x-ratelimit-reset-tokens", "soon",
			"x-ratelimit-remaining-requests", "59", "x-ratelimit-reset-requests", "1s",
		), 0},
		{"exhausted with missing reset ignores the others", headerOf(
			"x-ratelimit-remaining-tokens", "0",
			"x-ratelimit-remaining-requests", "59", "x-ratelimit-reset-requests", "1s",
		), 0},
		{"exhausted with absurd reset ignores the others", headerOf(
			"x-ratelimit-remaining-tokens", "0", "x-ratelimit-reset-tokens", "9000h",
			"x-ratelimit-remaining-requests", "59", "x-ratelimit-reset-requests", "1s",
		), 0},
		{"zero duration ignored", headerOf("x-ratelimit-remaining-tokens", "0", "x-ratelimit-reset-tokens", "0s"), 0},
		{"negative duration ignored", headerOf("x-ratelimit-remaining-tokens", "0", "x-ratelimit-reset-tokens", "-5s"), 0},
		{"bare number without unit ignored", headerOf("x-ratelimit-remaining-tokens", "0", "x-ratelimit-reset-tokens", "20"), 0},
		{"at MaxRetryAfter accepted", headerOf("x-ratelimit-remaining-tokens", "0", "x-ratelimit-reset-tokens", "8784h"), MaxRetryAfter.Milliseconds()},
		{"past MaxRetryAfter ignored", headerOf("x-ratelimit-remaining-tokens", "0", "x-ratelimit-reset-tokens", "8784h1ms"), 0},
		{"overflowing duration ignored", headerOf("x-ratelimit-remaining-tokens", "0", "x-ratelimit-reset-tokens", "999999999h"), 0},
		{"oversized header value ignored", headerOf("x-ratelimit-remaining-tokens", "0", "x-ratelimit-reset-tokens", strings.Repeat("0", 260)+"1s"), 0},
		{"bare x-ratelimit-reset is not guessed", headerOf(
			"x-ratelimit-remaining", "0", "x-ratelimit-reset", "1700000000000",
		), 0},
		{"anthropic exhausted input tokens", headerOf(
			"anthropic-ratelimit-requests-remaining", "49", "anthropic-ratelimit-requests-reset", rfc3339(5*time.Second),
			"anthropic-ratelimit-input-tokens-remaining", "0", "anthropic-ratelimit-input-tokens-reset", rfc3339(45*time.Second),
		), 45_000},
		{"anthropic exhausted priority output tokens", headerOf(
			"anthropic-priority-output-tokens-remaining", "0", "anthropic-priority-output-tokens-reset", rfc3339(12*time.Second),
			"anthropic-ratelimit-requests-remaining", "49", "anthropic-ratelimit-requests-reset", rfc3339(60*time.Second),
		), 12_000},
		{"anthropic exhausted fast input tokens", headerOf(
			"anthropic-fast-input-tokens-remaining", "0", "anthropic-fast-input-tokens-reset", rfc3339(8*time.Second),
		), 8_000},
		{"anthropic nothing exhausted gives no wait", headerOf(
			"anthropic-ratelimit-requests-remaining", "10", "anthropic-ratelimit-requests-reset", rfc3339(5*time.Second),
			"anthropic-ratelimit-tokens-remaining", "1000", "anthropic-ratelimit-tokens-reset", rfc3339(30*time.Second),
		), 0},
		{"anthropic past reset ignored", headerOf(
			"anthropic-ratelimit-tokens-remaining", "0", "anthropic-ratelimit-tokens-reset", rfc3339(-10*time.Second),
		), 0},
		{"anthropic reset past MaxRetryAfter ignored", headerOf(
			"anthropic-ratelimit-tokens-remaining", "0", "anthropic-ratelimit-tokens-reset", rfc3339(MaxRetryAfter+time.Second),
		), 0},
		{"anthropic far future RFC 3339 ignored", headerOf(
			"anthropic-ratelimit-tokens-remaining", "0", "anthropic-ratelimit-tokens-reset", "9999-12-31T23:59:59Z",
		), 0},
		{"anthropic fractional second rounds up", headerOf(
			"anthropic-ratelimit-tokens-remaining", "0", "anthropic-ratelimit-tokens-reset", now.Add(1500*time.Microsecond).Format(time.RFC3339Nano),
		), 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := RateLimitReset(tc.header, now); got != tc.want {
				t.Errorf("RateLimitReset = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestRateLimitRetryAfter(t *testing.T) {
	now := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	exhausted := []string{"x-ratelimit-remaining-tokens", "0", "x-ratelimit-reset-tokens", "20s"}
	with := func(kv ...string) http.Header { return headerOf(append(kv, exhausted...)...) }
	h := with("Retry-After", now.Format(http.TimeFormat))
	if got := RateLimitRetryAfter(llm.CodeRateLimit, h, now.Add(-500*time.Microsecond)); got != 1 {
		t.Errorf("HTTP date just ahead of now with a longer reset header = %d, want 1", got)
	}
	for _, tc := range []struct {
		name   string
		code   string
		header http.Header
		want   int64
	}{
		{"Retry-After beats reset header", llm.CodeRateLimit, with("Retry-After", "5"), 5_000},
		{"Retry-After HTTP date beats reset header", llm.CodeRateLimit, with("Retry-After", now.Add(12*time.Second).Format(http.TimeFormat)), 12_000},
		{"missing Retry-After falls back to reset header", llm.CodeRateLimit, with(), 20_000},
		{"zero Retry-After falls back to reset header", llm.CodeRateLimit, with("Retry-After", "0"), 20_000},
		{"unparseable Retry-After falls back to reset header", llm.CodeRateLimit, with("Retry-After", "later"), 20_000},
		{"past HTTP date Retry-After falls back to reset header", llm.CodeRateLimit, with("Retry-After", now.Add(-time.Minute).Format(http.TimeFormat)), 20_000},
		{"quota keeps Retry-After", llm.CodeQuota, with("Retry-After", "5"), 5_000},
		{"quota ignores reset headers", llm.CodeQuota, with(), 0},
		{"neither present returns 0", llm.CodeRateLimit, http.Header{}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := RateLimitRetryAfter(tc.code, tc.header, now); got != tc.want {
				t.Errorf("RateLimitRetryAfter = %d, want %d", got, tc.want)
			}
		})
	}
}
