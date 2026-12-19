package llm

import (
	"fmt"
	"maps"
	"net/http"
	"strings"
	"testing"
)

func TestExtractAndFilterRateLimitHeaders(t *testing.T) {
	h := http.Header{}
	h.Set("Anthropic-Ratelimit-Requests-Limit", " 50 ")
	h.Set("Anthropic-Priority-Input-Tokens-Remaining", "12000")
	h.Set("Anthropic-Fast-Output-Tokens-Reset", "2026-11-22T08:00:00Z")
	h.Set("X-Ratelimit-Limit-Requests", "60")
	h.Set("X-Ratelimit-Limit", "200")
	h.Set("Set-Cookie", "sid=secret")
	h.Set("Anthropic-Organization-Id", "org_123")
	h.Set("Openai-Organization", "org-456")
	h.Set("Authorization", "Bearer tok")

	gotAnt := ExtractRateLimitHeaders(FormatAnthropicMessages, h)
	if len(gotAnt) != 3 ||
		gotAnt["anthropic-ratelimit-requests-limit"] != "50" ||
		gotAnt["anthropic-priority-input-tokens-remaining"] != "12000" ||
		gotAnt["anthropic-fast-output-tokens-reset"] != "2026-11-22T08:00:00Z" {
		t.Fatalf("anthropic extracted = %+v", gotAnt)
	}

	gotOAI := ExtractRateLimitHeaders(FormatOpenAIChat, h)
	if len(gotOAI) != 2 ||
		gotOAI["x-ratelimit-limit-requests"] != "60" ||
		gotOAI["x-ratelimit-limit"] != "200" {
		t.Fatalf("openai chat extracted = %+v", gotOAI)
	}

	gotResp := ExtractRateLimitHeaders(FormatOpenAIResponses, h)
	if len(gotResp) != 2 || gotResp["x-ratelimit-limit-requests"] != "60" {
		t.Fatalf("openai responses extracted = %+v", gotResp)
	}

	if gotGem := ExtractRateLimitHeaders(FormatGeminiGenerate, h); gotGem != nil {
		t.Fatalf("gemini extracted = %+v, want nil", gotGem)
	}

	if filtered := FilterRateLimitHeaders(FormatOpenAIChat, gotAnt); filtered != nil {
		t.Errorf("chat filter kept anthropic headers: %+v", filtered)
	}
	if filtered := FilterRateLimitHeaders(FormatAnthropicMessages, gotOAI); filtered != nil {
		t.Errorf("anthropic filter kept openai headers: %+v", filtered)
	}
	if filtered := FilterRateLimitHeaders(FormatGeminiGenerate, gotOAI); filtered != nil {
		t.Errorf("gemini filter kept openai headers: %+v", filtered)
	}
}

func TestValidRateLimitHeaders(t *testing.T) {
	if err := ValidRateLimitHeaders(map[string]string{"x-ratelimit-limit-requests": "60"}); err != nil {
		t.Fatalf("valid header failed: %v", err)
	}
	if err := ValidRateLimitHeaders(map[string]string{"Set-Cookie": "a=b"}); err == nil {
		t.Errorf("Set-Cookie accepted, want error")
	}
	if err := ValidRateLimitHeaders(map[string]string{"X-Ratelimit-Limit-Requests": "60"}); err == nil {
		t.Errorf("uppercase header name accepted, want error")
	}
	if err := ValidRateLimitHeaders(map[string]string{"x-ratelimit-limit-requests": "60\r\nEvil: 1"}); err == nil {
		t.Errorf("CRLF value accepted, want error")
	}
	if err := ValidRateLimitHeaders(map[string]string{"x-ratelimit-limit-requests": strings.Repeat("a", MaxRateLimitHeaderValue+1)}); err == nil {
		t.Errorf("oversized value accepted, want error")
	}
}

func TestValidRateLimitHeaderValueShapes(t *testing.T) {
	for _, v := range []string{
		"-1", "0", "60", "150000", "1795248000000", "18446744073709551615",
		"2026-11-22T08:00:00Z", "2026-11-22T08:00:00.123456789Z", "2026-11-22T18:00:00+10:00",
		"1s", "6m0s", "17ms", "1h2m3.5s", "0s", "59.5s", "1h0m0s", "1.5ms", "250us", "250µs", "100ns", "5m", "2h",
	} {
		if !ValidRateLimitHeaderValue(v) {
			t.Errorf("%q rejected, want accepted", v)
		}
	}
	for _, v := range []string{
		"", " ", "org_sweep_ID_123", "sk-sweepSecret", "org-456", "acc_1a2b3c4d", "a1b2c3d4e5f6a7",
		"-2", "-0", "-10", "--1", "-1.0", "- 1", "-1s", "+1", "1.5", "1e3", "0x10", "1,000", "60 requests", " 60", "60 ", "60\r\nEvil: 1", "60\n",
		"123456789012345678901", "ms", "s", "1x", "1s6m", "6m0s6m0s", "1h1h", "-1s", "1ms1s", ".5s",
		"2026-11-22", "2026-11-22 08:00:00Z", "2026-11-22T08:00:00", "2026-11-22t08:00:00z", "2026-11-22T08:00:00Z extra",
		"2026-11-22T08:00:00+1000", strings.Repeat("1", MaxRateLimitHeaderValue+1), strings.Repeat("a", 30),
	} {
		if ValidRateLimitHeaderValue(v) {
			t.Errorf("%q accepted, want rejected", v)
		}
	}
}

func TestRateLimitHeadersDropValuesOfOtherShapes(t *testing.T) {
	h := http.Header{}
	h.Set("x-ratelimit-limit-requests", "org_sweep_ID_123")
	h.Set("x-ratelimit-limit-tokens", "sk-sweepSecret")
	h.Set("x-ratelimit-remaining-requests", "59")
	h.Set("x-ratelimit-reset-requests", "6m0s")
	got := ExtractRateLimitHeaders(FormatOpenAIChat, h)
	if len(got) != 2 || got["x-ratelimit-remaining-requests"] != "59" || got["x-ratelimit-reset-requests"] != "6m0s" {
		t.Errorf("extracted = %+v, want only the count and the duration", got)
	}
	filtered := FilterRateLimitHeaders(FormatOpenAIChat, map[string]string{
		"x-ratelimit-limit-requests": "org_sweep_ID_123", "x-ratelimit-remaining-requests": " 59 ",
	})
	if len(filtered) != 1 || filtered["x-ratelimit-remaining-requests"] != "59" {
		t.Errorf("filtered = %+v, want only the count", filtered)
	}
	if err := ValidRateLimitHeaders(map[string]string{"x-ratelimit-limit-requests": "org_sweep_ID_123"}); err == nil {
		t.Errorf("an ID value passed ValidRateLimitHeaders")
	}
}

func TestPlainRateLimitValue(t *testing.T) {
	for _, v := range []string{
		"2026-11-22T08:00:00Z", "2026-11-22T18:00:00+10:00",
		"1s", "6m0s", "17ms", "1h2m3.5s", "0s", "59.5s", "1h0m0s", "1.5ms", "250us", "100ns", "5m", "2h", "9999h9999m9999.999s",
	} {
		if !PlainRateLimitValue(v) {
			t.Errorf("%q not plain, want plain", v)
		}
	}
	for _, v := range []string{
		"", "60", "-1", "4829175306", "org_sweep_ID_123",
		"4829175306s", "12345s", "1h2m12345s", "12345ms", "1.5555s", "1.5555ms", "1h2m3.1234s", "6m0s ",
		"2026-11-22T08:00:00.5Z", "2026-11-22T08:00:00.4829175306Z", "2026-11-22T08:00:00", "2026-11-22",
		strings.Repeat("1", 41) + "s",
	} {
		if PlainRateLimitValue(v) {
			t.Errorf("%q plain, want not plain", v)
		}
	}
}

func TestCodexRateLimitHeaderNames(t *testing.T) {
	accepted := []string{
		"x-codex-primary-used-percent", "x-codex-primary-window-minutes", "x-codex-primary-reset-at",
		"x-codex-secondary-used-percent", "x-codex-secondary-window-minutes", "x-codex-secondary-reset-at",
		"x-codex-secondary-primary-used-percent", "x-codex-bengalfox-secondary-reset-at",
		"x-codex-gpt-6-luna-primary-window-minutes", "x-codex-a-b-c-d-e-f-g-h-primary-reset-at",
		"x-codex-credits-has-credits", "x-codex-credits-unlimited", "x-codex-credits-balance",
		"x-codex-rate-limit-reached-type",
	}
	refused := []string{
		"x-codex-limit-name", "x-codex-bengalfox-limit-name", "x-codex-promo-message", "x-codex-active-limit",
		"x-codex-turn-state", "x-models-etag", "x-codexfoo-primary-used-percent", "x-codex-primary",
		"x-codex--primary-used-percent", "x-codex-a_b-primary-used-percent", "x-codex-primary-used-percent-x",
		"x-codex-primary-used_percent", "x-other-primary-used-percent", "codex-primary-used-percent",
		"x-codex-a-b-c-d-e-f-g-h-i-primary-reset-at",
		"x-codex-" + strings.Repeat("a", 64) + "-secondary-window-minutes",
		"x-codex-\u212aey-primary-used-percent", "x-codex-primary-used-percent\x00",
		"x-codex-credits-balance-x", "x-codex-credits",
	}
	for _, n := range accepted {
		if !AllowedRateLimitHeader(FormatOpenAIResponses, n) {
			t.Errorf("responses refused %q", n)
		}
		if !AllowedRateLimitHeader(FormatOpenAIResponses, strings.ToUpper(n)) {
			t.Errorf("responses refused %q", strings.ToUpper(n))
		}
		for _, f := range []string{FormatOpenAIChat, FormatAnthropicMessages, FormatGeminiGenerate} {
			if AllowedRateLimitHeader(f, n) {
				t.Errorf("%s allowed %q", f, n)
			}
		}
		if err := ValidRateLimitHeaders(map[string]string{n: "1"}); err != nil && !strings.Contains(err.Error(), "invalid value") {
			t.Errorf("ValidRateLimitHeaders refused the name %q: %v", n, err)
		}
		if err := ValidRateLimitHeaders(map[string]string{strings.ToUpper(n): "1"}); err == nil {
			t.Errorf("ValidRateLimitHeaders accepted the upper-case %q", strings.ToUpper(n))
		}
	}
	for _, n := range refused {
		if AllowedRateLimitHeader(FormatOpenAIResponses, n) {
			t.Errorf("responses allowed %q", n)
		}
		if err := ValidRateLimitHeaders(map[string]string{n: "1"}); err == nil {
			t.Errorf("ValidRateLimitHeaders accepted %q", n)
		}
	}
}

func TestCodexRateLimitHeaderValues(t *testing.T) {
	for _, tc := range []struct {
		name          string
		good, refused []string
	}{
		{"x-codex-primary-used-percent", []string{"0", "42", "42.5", "100.0", "7.25", "150", "9999.9999"},
			[]string{"-1", "42.", ".5", "1e2", "42.55555", "12345", "NaN", "inf", "42%", "4 2"}},
		{"x-codex-bengalfox-secondary-used-percent", []string{"80"}, []string{"80.123456"}},
		{"x-codex-primary-window-minutes", []string{"0", "300", "10080"}, []string{"-300", "300.5", "5h", "6m0s"}},
		{"x-codex-secondary-reset-at", []string{"1704069000", "9223372036854775807"},
			[]string{"-1", "2026-11-22T08:00:00Z", "1704069000.5", "123456789012345678901", "9223372036854775808", "99999999999999999999"}},
		{"x-codex-credits-has-credits", []string{"true", "false", "True", "FALSE", "1", "0"}, []string{"yes", "no", "t", "2", "truee", "fal\u017fe", "TRU\u0130"}},
		{"x-codex-credits-unlimited", []string{"false", "1"}, []string{"on", "-1"}},
		{"x-codex-credits-balance", []string{"0", "12.50", "1234567890.1234"}, []string{"-1", "12,50", "$12.50", "12345678901", "1.23456", "1e3"}},
		{"x-codex-rate-limit-reached-type", []string{"rate_limit_reached", "workspace_owner_credits_depleted",
			"workspace_member_credits_depleted", "workspace_owner_usage_limit_reached", "workspace_member_usage_limit_reached"},
			[]string{"RATE_LIMIT_REACHED", "rate_limit", "other", "rate-limit-reached"}},
	} {
		for _, v := range tc.good {
			if err := ValidRateLimitHeaders(map[string]string{tc.name: v}); err != nil {
				t.Errorf("%s: %q refused: %v", tc.name, v, err)
			}
			if got := FilterRateLimitHeaders(FormatOpenAIResponses, map[string]string{tc.name: v}); got[tc.name] != v {
				t.Errorf("%s: %q filtered to %v", tc.name, v, got)
			}
		}
		for _, v := range append(tc.refused, "", " ", "sk-sweepSecret", "org_sweep_ID_123", "a1b2c3d4", "42\r\nEvil: 1") {
			if err := ValidRateLimitHeaders(map[string]string{tc.name: v}); err == nil {
				t.Errorf("%s: %q accepted", tc.name, v)
			}
			if got := FilterRateLimitHeaders(FormatOpenAIResponses, map[string]string{tc.name: v}); got != nil {
				t.Errorf("%s: %q kept as %v", tc.name, v, got)
			}
		}
	}
	if err := ValidRateLimitHeaders(map[string]string{"x-ratelimit-limit-requests": "true"}); err == nil {
		t.Errorf("a Codex boolean passed for an OpenAI name")
	}
}

func TestExtractCodexRateLimitHeaders(t *testing.T) {
	h := http.Header{}
	h.Set("X-Codex-Primary-Used-Percent", " 42.5 ")
	h.Set("X-Codex-Primary-Window-Minutes", "300")
	h.Set("X-Codex-Primary-Reset-At", "1796376573")
	h.Set("X-Codex-Bengalfox-Secondary-Reset-At", "1794270000")
	h.Set("X-Codex-Credits-Has-Credits", "True")
	h.Set("X-Codex-Credits-Balance", "12.50")
	h.Set("X-Codex-Rate-Limit-Reached-Type", "rate_limit_reached")
	h.Set("X-Codex-Secondary-Used-Percent", "sk-sweepSecret")
	h.Set("X-Codex-Limit-Name", "GPT-6-Luna")
	h.Set("X-Codex-Promo-Message", "Upgrade now")
	h.Set("X-Codex-Active-Limit", "codex")
	h.Set("X-Ratelimit-Remaining-Requests", "59")
	want := map[string]string{
		"x-codex-primary-used-percent":         "42.5",
		"x-codex-primary-window-minutes":       "300",
		"x-codex-primary-reset-at":             "1796376573",
		"x-codex-bengalfox-secondary-reset-at": "1794270000",
		"x-codex-credits-has-credits":          "True",
		"x-codex-credits-balance":              "12.50",
		"x-codex-rate-limit-reached-type":      "rate_limit_reached",
		"x-ratelimit-remaining-requests":       "59",
	}
	got := ExtractRateLimitHeaders(FormatOpenAIResponses, h)
	if !maps.Equal(got, want) {
		t.Errorf("responses extracted = %v, want %v", got, want)
	}
	if err := ValidRateLimitHeaders(got); err != nil {
		t.Errorf("extracted headers fail ValidRateLimitHeaders: %v", err)
	}
	if got := ExtractRateLimitHeaders(FormatOpenAIChat, h); !maps.Equal(got, map[string]string{"x-ratelimit-remaining-requests": "59"}) {
		t.Errorf("chat extracted = %v", got)
	}
	if got := ExtractRateLimitHeaders(FormatAnthropicMessages, h); got != nil {
		t.Errorf("anthropic extracted = %v", got)
	}
	for _, f := range []string{FormatOpenAIChat, FormatAnthropicMessages, FormatGeminiGenerate} {
		if got := FilterRateLimitHeaders(f, want); f != FormatOpenAIChat && got != nil || f == FormatOpenAIChat && len(got) != 1 {
			t.Errorf("%s filter kept %v", f, got)
		}
	}
	if got := FilterRateLimitHeaders(FormatOpenAIResponses, want); !maps.Equal(got, want) {
		t.Errorf("responses filter kept %v, want %v", got, want)
	}
}

func TestCodexRateLimitHeadersAreCapped(t *testing.T) {
	h := http.Header{}
	h.Set("X-Codex-Primary-Used-Percent", "1")
	h.Set("X-Codex-Credits-Balance", "3")
	for i := range 40 {
		h.Set(fmt.Sprintf("X-Codex-Family%02d-Primary-Used-Percent", i), "2")
	}
	got := ExtractRateLimitHeaders(FormatOpenAIResponses, h)
	if len(got) != MaxRateLimitHeaders || got["x-codex-primary-used-percent"] != "1" || got["x-codex-credits-balance"] != "3" ||
		got["x-codex-family00-primary-used-percent"] != "2" || got["x-codex-family39-primary-used-percent"] != "" {
		t.Errorf("extracted %d headers: %v", len(got), got)
	}
	if err := ValidRateLimitHeaders(got); err != nil {
		t.Error(err)
	}
	many := map[string]string{}
	for i := range 40 {
		many[fmt.Sprintf("x-codex-family%02d-primary-used-percent", i)] = "2"
	}
	if got := FilterRateLimitHeaders(FormatOpenAIResponses, many); len(got) != MaxRateLimitHeaders || got["x-codex-family00-primary-used-percent"] != "2" {
		t.Errorf("filtered %d headers", len(got))
	}
	many["x-ratelimit-limit-requests"] = "100"
	many["x-codex-primary-used-percent"] = "1"
	many["x-codex-secondary-used-percent"] = "5"
	got = FilterRateLimitHeaders(FormatOpenAIResponses, many)
	if len(got) != MaxRateLimitHeaders || got["x-ratelimit-limit-requests"] != "100" || got["x-codex-primary-used-percent"] != "1" ||
		got["x-codex-secondary-used-percent"] != "5" || got["x-codex-family00-primary-used-percent"] != "2" {
		t.Errorf("filter dropped a fixed name: %d headers %v", len(got), got)
	}
}

func TestCodexRateLimitFamily(t *testing.T) {
	for name, want := range map[string]string{
		"x-codex-bengalfox-primary-used-percent": "bengalfox",
		"X-Codex-Gpt-6-Luna-Secondary-Reset-At":  "gpt-6-luna",
		"x-codex-primary-used-percent":           "",
		"x-codex-credits-balance":                "",
		"x-ratelimit-limit-requests":             "",
		"x-codex-limit-name":                     "",
	} {
		if lower, start, end := CodexRateLimitFamily(name); lower[start:end] != want || lower != strings.ToLower(name) {
			t.Errorf("%s: %q family %q, want %q", name, lower, lower[start:end], want)
		}
	}
}

func TestCodexRateLimitHeaderName(t *testing.T) {
	for _, n := range []string{"x-codex-primary-used-percent", "X-Codex-Bengalfox-Secondary-Reset-At", " x-codex-credits-balance "} {
		if !CodexRateLimitHeaderName(n) {
			t.Errorf("%q is not a Codex name", n)
		}
	}
	for _, n := range []string{"x-ratelimit-limit-requests", "anthropic-ratelimit-requests-limit", "x-codex-limit-name", "x-codex-promo-message", "x-codex-turn-state", "x-codex-primary-used-perc\u0130nt"} {
		if CodexRateLimitHeaderName(n) {
			t.Errorf("%q is a Codex name", n)
		}
	}
}

func TestAnthropicUnifiedRateLimitHeaders(t *testing.T) {
	h := http.Header{}
	h.Set("Anthropic-Ratelimit-Unified-Status", "allowed_warning")
	h.Set("Anthropic-Ratelimit-Unified-Reset", "1796977445")
	h.Set("Anthropic-Ratelimit-Unified-Representative-Claim", "five_hour")
	h.Set("Anthropic-Ratelimit-Unified-Fallback", "available")
	h.Set("Anthropic-Ratelimit-Unified-5h-Utilization", " 0.37 ")
	h.Set("Anthropic-Ratelimit-Unified-7d_oi-Status", "rejected")
	h.Set("Anthropic-Ratelimit-Unified-7d_oi-Reset", "1796977445")
	h.Set("Anthropic-Ratelimit-Unified-Overage-Disabled-Reason", "org_level_disabled")
	h.Set("Anthropic-Ratelimit-Unified-Overage-In-Use", "false")
	h.Set("Anthropic-Ratelimit-Unified-Overage-Surpassed-Threshold", "0.75")
	h.Set("Anthropic-Ratelimit-Requests-Remaining", "9")
	want := map[string]string{
		"anthropic-ratelimit-unified-status":                      "allowed_warning",
		"anthropic-ratelimit-unified-reset":                       "1796977445",
		"anthropic-ratelimit-unified-representative-claim":        "five_hour",
		"anthropic-ratelimit-unified-fallback":                    "available",
		"anthropic-ratelimit-unified-5h-utilization":              "0.37",
		"anthropic-ratelimit-unified-7d_oi-status":                "rejected",
		"anthropic-ratelimit-unified-7d_oi-reset":                 "1796977445",
		"anthropic-ratelimit-unified-overage-disabled-reason":     "org_level_disabled",
		"anthropic-ratelimit-unified-overage-in-use":              "false",
		"anthropic-ratelimit-unified-overage-surpassed-threshold": "0.75",
		"anthropic-ratelimit-requests-remaining":                  "9",
	}
	got := ExtractRateLimitHeaders(FormatAnthropicMessages, h)
	if !maps.Equal(got, want) {
		t.Errorf("extracted = %v, want %v", got, want)
	}
	if err := ValidRateLimitHeaders(got); err != nil {
		t.Errorf("extracted headers fail ValidRateLimitHeaders: %v", err)
	}
	if got := FilterRateLimitHeaders(FormatAnthropicMessages, want); !maps.Equal(got, want) {
		t.Errorf("anthropic filter kept %v, want %v", got, want)
	}
	for _, f := range []string{FormatOpenAIChat, FormatOpenAIResponses, FormatGeminiGenerate} {
		if got := FilterRateLimitHeaders(f, want); len(got) != 0 {
			t.Errorf("%s filter kept %v", f, got)
		}
	}
	for _, n := range []string{"Anthropic-Ratelimit-Unified-5h-Status", " anthropic-ratelimit-unified-overage-reset "} {
		if !AnthropicUnifiedRateLimitHeaderName(n) || !AllowedRateLimitHeader(FormatAnthropicMessages, n) {
			t.Errorf("%q is not allowed", n)
		}
	}
	for _, n := range []string{"anthropic-ratelimit-requests-limit", "anthropic-ratelimit-unified-upgrade-paths", "anthropic-ratelimit-unified-1h-status", "x-codex-primary-used-percent"} {
		if AnthropicUnifiedRateLimitHeaderName(n) {
			t.Errorf("%q counted as a unified header", n)
		}
	}
}

func TestAnthropicUnifiedRateLimitValuesAreShaped(t *testing.T) {
	for name, v := range map[string]string{
		"anthropic-ratelimit-unified-status":               "sk-ant-oat01-abc",
		"anthropic-ratelimit-unified-5h-status":            "Allowed",
		"anthropic-ratelimit-unified-5h-reset":             "soon",
		"anthropic-ratelimit-unified-7d-utilization":       "12%",
		"anthropic-ratelimit-unified-overage-in-use":       "true\r\nSet-Cookie: a=b",
		"anthropic-ratelimit-unified-representative-claim": "",
	} {
		if err := ValidRateLimitHeaders(map[string]string{name: v}); err == nil {
			t.Errorf("%s: %q was accepted", name, v)
		}
		if got := FilterRateLimitHeaders(FormatAnthropicMessages, map[string]string{name: v}); got != nil {
			t.Errorf("%s: %q was kept", name, v)
		}
	}
}

func TestAnthropicUnifiedRateLimitHeadersComeFirstUnderTheCap(t *testing.T) {
	h := http.Header{}
	for _, n := range anthropicPerMinuteRateLimitHeaders {
		h.Set(n, "1")
	}
	for _, n := range anthropicUnifiedRateLimitHeaders {
		switch {
		case strings.HasSuffix(n, "-reset"), strings.HasSuffix(n, "-utilization"), strings.HasSuffix(n, "-surpassed-threshold"):
			h.Set(n, "1")
		default:
			h.Set(n, "allowed")
		}
	}
	extracted := ExtractRateLimitHeaders(FormatAnthropicMessages, h)
	filtered := FilterRateLimitHeaders(FormatAnthropicMessages, flatten(h))
	for what, got := range map[string]map[string]string{"extract": extracted, "filter": filtered} {
		if len(got) != MaxRateLimitHeaders {
			t.Errorf("%s kept %d headers, want %d", what, len(got), MaxRateLimitHeaders)
		}
		for _, n := range anthropicUnifiedRateLimitHeaders {
			if got[n] == "" {
				t.Errorf("%s dropped %s under the cap", what, n)
			}
		}
	}
}

func TestAnthropicUnifiedResetValues(t *testing.T) {
	name := "anthropic-ratelimit-unified-reset"
	for v, ok := range map[string]bool{"1796977445": true, "2026-12-11T07:24:05Z": true, "-1": false, "6m0s": false, "soon": false, "": false} {
		if got := ValidRateLimitHeaders(map[string]string{name: v}) == nil; got != ok {
			t.Errorf("%q accepted = %v, want %v", v, got, ok)
		}
	}
}

func TestWithoutRateLimitHeaders(t *testing.T) {
	h := map[string]string{"a": "1", "b": "2"}
	if got := WithoutRateLimitHeaders(h, func(n string) bool { return n == "a" }); !maps.Equal(got, map[string]string{"b": "2"}) || len(h) != 2 {
		t.Errorf("got %v, input %v", got, h)
	}
	if got := WithoutRateLimitHeaders(h, func(string) bool { return false }); !maps.Equal(got, h) {
		t.Errorf("nothing to drop: %v", got)
	}
	if got := WithoutRateLimitHeaders(h, func(string) bool { return true }); got != nil {
		t.Errorf("everything dropped: %v", got)
	}
}

func flatten(h http.Header) map[string]string {
	out := make(map[string]string, len(h))
	for k := range h {
		out[k] = h.Get(k)
	}
	return out
}
