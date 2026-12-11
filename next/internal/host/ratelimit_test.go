package host

import (
	"maps"
	"slices"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

func TestRateLimitHeadersMinorGating(t *testing.T) {
	if RateLimitHeadersMinor != 34 {
		t.Fatalf("RateLimitHeadersMinor = %d, want 34", RateLimitHeadersMinor)
	}
	if protocol.Minor < RateLimitHeadersMinor {
		t.Fatalf("protocol.Minor = %d, want >= %d", protocol.Minor, RateLimitHeadersMinor)
	}
	start := llm.Event{
		Type: llm.EventResponseStart,
		Response: &llm.ResponseInfo{
			ID:      "r1",
			Model:   "m",
			Format:  llm.FormatOpenAIChat,
			Headers: map[string]string{"x-ratelimit-limit-requests": "60"},
		},
	}
	errEv := llm.Event{
		Type: llm.EventError,
		Error: &llm.Error{
			Code:    llm.CodeRateLimit,
			Message: "limited",
			Headers: map[string]string{"x-ratelimit-remaining": "0"},
		},
	}

	oldExt := &Extension{info: protocol.Info{ProtocolMinor: RateLimitHeadersMinor - 1}}
	gotOldStart := oldExt.normalizeEvent(start)
	if gotOldStart.Response.Headers != nil {
		t.Errorf("minor %d kept Response.Headers: %+v, want nil", RateLimitHeadersMinor-1, gotOldStart.Response.Headers)
	}
	gotOldErr := oldExt.normalizeEvent(errEv)
	if gotOldErr.Error.Headers != nil {
		t.Errorf("minor %d kept Error.Headers: %+v, want nil", RateLimitHeadersMinor-1, gotOldErr.Error.Headers)
	}

	newExt := &Extension{info: protocol.Info{ProtocolMinor: RateLimitHeadersMinor}}
	gotNewStart := newExt.normalizeEvent(start)
	if gotNewStart.Response.Headers["x-ratelimit-limit-requests"] != "60" {
		t.Errorf("minor %d Response.Headers = %+v, want preserved", RateLimitHeadersMinor, gotNewStart.Response.Headers)
	}
	gotNewErr := newExt.normalizeEvent(errEv)
	if gotNewErr.Error.Headers["x-ratelimit-remaining"] != "0" {
		t.Errorf("minor %d Error.Headers = %+v, want preserved", RateLimitHeadersMinor, gotNewErr.Error.Headers)
	}
}

func TestCodexRateLimitHeadersNeedMinor50(t *testing.T) {
	headers := func() map[string]string {
		return map[string]string{"x-ratelimit-limit-requests": "60", "x-codex-primary-used-percent": "42", "x-codex-bengalfox-primary-reset-at": "1704069000"}
	}
	for _, tc := range []struct {
		minor int
		want  []string
	}{
		{CodexRateLimitHeadersMinor - 1, []string{"x-ratelimit-limit-requests"}},
		{CodexRateLimitHeadersMinor, []string{"x-codex-bengalfox-primary-reset-at", "x-codex-primary-used-percent", "x-ratelimit-limit-requests"}},
	} {
		ext := &Extension{info: protocol.Info{ProtocolMinor: tc.minor}}
		start := ext.normalizeEvent(llm.Event{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "r1", Format: llm.FormatOpenAIResponses, Headers: headers()}})
		errEv := ext.normalizeEvent(llm.Event{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeRateLimit, Message: "limited", Headers: headers()}})
		for what, got := range map[string]map[string]string{"response.start": start.Response.Headers, "error": errEv.Error.Headers} {
			if keys := slices.Sorted(maps.Keys(got)); !slices.Equal(keys, tc.want) {
				t.Errorf("minor %d %s headers %v, want %v", tc.minor, what, keys, tc.want)
			}
		}
	}
}

func TestAnthropicUnifiedRateLimitHeadersNeedMinor60(t *testing.T) {
	headers := func() map[string]string {
		return map[string]string{
			"anthropic-ratelimit-requests-limit":            "60",
			"anthropic-ratelimit-unified-status":            "allowed",
			"anthropic-ratelimit-unified-7d_oi-utilization": "0.12",
		}
	}
	for _, tc := range []struct {
		minor int
		want  []string
	}{
		{UnifiedRateLimitHeadersMinor - 1, []string{"anthropic-ratelimit-requests-limit"}},
		{UnifiedRateLimitHeadersMinor, []string{"anthropic-ratelimit-requests-limit", "anthropic-ratelimit-unified-7d_oi-utilization", "anthropic-ratelimit-unified-status"}},
	} {
		ext := &Extension{info: protocol.Info{ProtocolMinor: tc.minor}}
		start := ext.normalizeEvent(llm.Event{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "r1", Format: llm.FormatAnthropicMessages, Headers: headers()}})
		errEv := ext.normalizeEvent(llm.Event{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeRateLimit, Message: "limited", Headers: headers()}})
		for what, got := range map[string]map[string]string{"response.start": start.Response.Headers, "error": errEv.Error.Headers} {
			if keys := slices.Sorted(maps.Keys(got)); !slices.Equal(keys, tc.want) {
				t.Errorf("minor %d %s headers %v, want %v", tc.minor, what, keys, tc.want)
			}
		}
	}
}
