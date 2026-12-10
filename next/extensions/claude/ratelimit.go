package main

import (
	"encoding/json"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/sdk"
)

// Anthropic's rate-limit headers. A Claude subscription has a shared 5-hour window and a shared
// 7-day window that every model draws on, a 7-day window of its own for some models (7d_oi), and
// overage (paid use past the windows). The aggregate unified status is the one that refused the
// request, the representative claim names which.
const (
	hUnifiedStatus  = "Anthropic-Ratelimit-Unified-Status"
	hUnifiedReset   = "Anthropic-Ratelimit-Unified-Reset"
	h5hStatus       = "Anthropic-Ratelimit-Unified-5h-Status"
	h5hReset        = "Anthropic-Ratelimit-Unified-5h-Reset"
	h5hUtilization  = "Anthropic-Ratelimit-Unified-5h-Utilization"
	h7dStatus       = "Anthropic-Ratelimit-Unified-7d-Status"
	h7dReset        = "Anthropic-Ratelimit-Unified-7d-Reset"
	h7dUtilization  = "Anthropic-Ratelimit-Unified-7d-Utilization"
	h7dOIStatus     = "Anthropic-Ratelimit-Unified-7d_oi-Status"
	h7dOIReset      = "Anthropic-Ratelimit-Unified-7d_oi-Reset"
	hOverageStatus  = "Anthropic-Ratelimit-Unified-Overage-Status"
	hOverageReset   = "Anthropic-Ratelimit-Unified-Overage-Reset"
	hOverageReason  = "Anthropic-Ratelimit-Unified-Overage-Disabled-Reason"
	hRepresentative = "Anthropic-Ratelimit-Unified-Representative-Claim"
)

// maxLimitWait is the longest window Anthropic has (7 days) plus an hour for clock skew. A later
// reset is a billing boundary, not a rate limit to wait out.
const maxLimitWait = 7*24*time.Hour + time.Hour

func rateLimit(h http.Header, body []byte, modelLevelCooling bool, now time.Time) (code, scope string, wait time.Duration, window int64) {
	unified, s5h, s7d, s7dOI := limitStatus(h, hUnifiedStatus), limitStatus(h, h5hStatus), limitStatus(h, h7dStatus), limitStatus(h, h7dOIStatus)
	modelOnly := overageOrModelOnly(h, unified, s5h, s7d, s7dOI)
	code, scope = llm.CodeRateLimit, llm.ScopeModel
	if s5h == "rejected" || s7d == "rejected" || (unified == "rejected" && !modelOnly) {
		code = llm.CodeQuota
		if !modelLevelCooling {
			scope = llm.ScopeCredential
		}
	}

	var latest, reset5h, reset7d, reset7dOI time.Time
	consider := func(t time.Time, ok bool) time.Time {
		if !ok || !t.After(now) || t.Sub(now) > maxLimitWait {
			return time.Time{}
		}
		if t.After(latest) {
			latest = t
		}
		return t
	}
	if !modelOnly {
		consider(parseRetryAfter(h.Get("Retry-After"), now))
	}
	if s5h == "rejected" {
		reset5h = consider(parseReset(h.Get(h5hReset)))
	}
	if s7d == "rejected" {
		reset7d = consider(parseReset(h.Get(h7dReset)))
	}
	if s7dOI == "rejected" && !modelOnly {
		reset7dOI = consider(parseReset(h.Get(h7dOIReset)))
	}
	unifiedApplies := !modelOnly && (unified == "rejected" || s5h == "rejected" || s7d == "rejected" || s7dOI == "rejected" ||
		(unified == "" && !windowAllowed(s5h) && !windowAllowed(s7d)))
	if raw := h.Get(hUnifiedReset); unifiedApplies && raw != "" && !perMinuteLimit(h, body, now) && !billingBoundary(h, raw) {
		consider(parseReset(raw))
	}
	if latest.IsZero() && !modelOnly && code == llm.CodeRateLimit {
		if ms := sdk.RateLimitReset(h, now); ms > 0 {
			consider(now.Add(time.Duration(ms)*time.Millisecond), true)
		}
	}
	if latest.IsZero() {
		return code, scope, 0, 0
	}
	return code, scope, latest.Sub(now), windowOf(latest, reset5h, reset7d, reset7dOI)
}

func windowOf(latest, reset5h, reset7d, reset7dOI time.Time) int64 {
	governing, window := reset7d, int64(7*24*60)
	if reset5h.After(governing) {
		governing, window = reset5h, 5*60
	}
	if governing.IsZero() || reset7dOI.After(governing) || latest.Sub(governing) > time.Minute {
		return 0
	}
	return window
}

func limitStatus(h http.Header, name string) string {
	return strings.ToLower(strings.TrimSpace(h.Get(name)))
}

func windowAllowed(s string) bool { return s == "allowed" || s == "allowed_warning" }

// overageOrModelOnly reports whether a refusal is of only overage or a model's own 7-day window
// while the shared windows still have room: allowed, or left out of the reply where Anthropic
// leaves them out when it did not evaluate them.
func overageOrModelOnly(h http.Header, unified, s5h, s7d, s7dOI string) bool {
	if s5h == "rejected" || s7d == "rejected" {
		return false
	}
	claim := limitStatus(h, hRepresentative)
	if s7dOI != "rejected" && limitStatus(h, hOverageStatus) != "rejected" && strings.TrimSpace(h.Get(hOverageReason)) == "" && !strings.Contains(claim, "overage") {
		return false
	}
	ok5h, ok7d := windowAllowed(s5h), windowAllowed(s7d)
	switch {
	case ok5h && ok7d:
		return true
	case ok7d && s5h == "" && (utilizationHealthy(h.Get(h5hUtilization)) || (unified == "rejected" && len(h.Values(h5hUtilization)) == 0)):
		return true
	case ok5h && s7d == "" && utilizationHealthy(h.Get(h7dUtilization)):
		return true
	}
	if unified == "rejected" && s5h == "" && s7d == "" && strings.Contains(claim, "overage") {
		u5, u7 := h.Get(h5hUtilization), h.Get(h7dUtilization)
		return (strings.TrimSpace(u5) == "" || utilizationHealthy(u5)) && (strings.TrimSpace(u7) == "" || utilizationHealthy(u7))
	}
	return false
}

func utilizationHealthy(raw string) bool {
	u, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
	return err == nil && !math.IsNaN(u) && !math.IsInf(u, 0) && u >= 0 && u < 1
}

// perMinuteLimit reports a refusal of one of the per-minute limits, which has no window: the
// body is exactly one of Anthropic's per-minute messages (letter case and surrounding spaces
// aside), no quota status header has a value, and there is one Retry-After within the limits.
// Then the aggregate reset, which may be hours away, is not waited for.
func perMinuteLimit(h http.Header, body []byte, now time.Time) bool {
	var e struct {
		Error struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &e) != nil || e.Error.Type != "rate_limit_error" {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(e.Error.Message)) {
	case "this request would exceed the requests per minute rate limit. please try again later.",
		"this request would exceed the input tokens per minute rate limit. please try again later.",
		"this request would exceed the output tokens per minute rate limit. please try again later.":
	default:
		return false
	}
	for _, name := range []string{hUnifiedStatus, h5hStatus, h7dStatus, h7dOIStatus, hOverageStatus} {
		for _, v := range h.Values(name) {
			if strings.TrimSpace(v) != "" {
				return false
			}
		}
	}
	ra := h.Values("Retry-After")
	if len(ra) != 1 {
		return false
	}
	t, ok := parseRetryAfter(ra[0], now)
	return ok && t.After(now) && t.Sub(now) <= maxLimitWait
}

func billingBoundary(h http.Header, unifiedReset string) bool {
	if !strings.Contains(limitStatus(h, hRepresentative), "overage") {
		return false
	}
	u, ok1 := parseReset(unifiedReset)
	o, ok2 := parseReset(h.Get(hOverageReset))
	return ok1 && ok2 && u.Equal(o)
}

func parseReset(raw string) (time.Time, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, false
	}
	if sec, err := strconv.ParseFloat(raw, 64); err == nil {
		if sec <= 0 || sec > math.MaxInt64/2 {
			return time.Time{}, false
		}
		whole := math.Floor(sec)
		return time.Unix(int64(whole), int64((sec-whole)*1e9)), true
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t, true
	}
	if t, err := http.ParseTime(raw); err == nil {
		return t, true
	}
	return time.Time{}, false
}

func parseRetryAfter(raw string, now time.Time) (time.Time, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, false
	}
	if sec, err := strconv.ParseFloat(raw, 64); err == nil {
		if sec <= 0 || sec > maxLimitWait.Seconds()*2 {
			return time.Time{}, false
		}
		return now.Add(time.Duration(sec * float64(time.Second))), true
	}
	if t, err := http.ParseTime(raw); err == nil {
		return t, true
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t, true
	}
	return time.Time{}, false
}
