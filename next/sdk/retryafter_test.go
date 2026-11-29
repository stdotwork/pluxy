package sdk

import (
	"net/http"
	"testing"
	"time"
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
	if got := RetryAfter(date(10*time.Second), now.Add(500*time.Millisecond)); got != 9500 {
		t.Errorf("date measured from a fractional now = %d, want 9500", got)
	}
}
