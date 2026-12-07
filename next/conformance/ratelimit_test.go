package conformance

import (
	"testing"

	"github.com/stdotwork/pluxy/next/internal/host"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

func TestConformanceRateLimitHeaders(t *testing.T) {
	if protocol.Minor < host.RateLimitHeadersMinor {
		t.Fatalf("protocol.Minor = %d, want >= %d", protocol.Minor, host.RateLimitHeadersMinor)
	}

	valid := []llm.Event{
		{
			Type: llm.EventResponseStart,
			Response: &llm.ResponseInfo{
				ID:      "r1",
				Model:   "m",
				Format:  llm.FormatOpenAIChat,
				Headers: map[string]string{"x-ratelimit-limit-requests": "60"},
			},
		},
		{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop}},
	}
	if err := checkReplyRateLimitHeaders(valid); err != nil {
		t.Fatalf("valid response headers failed: %v", err)
	}

	validErr := []llm.Event{
		{
			Type: llm.EventError,
			Error: &llm.Error{
				Code:    llm.CodeRateLimit,
				Message: "limited",
				Headers: map[string]string{"x-ratelimit-limit": "200"},
			},
		},
	}
	if err := checkReplyRateLimitHeaders(validErr); err != nil {
		t.Fatalf("valid error headers failed: %v", err)
	}

	codex := map[string]string{
		"x-codex-primary-used-percent":         "42.5",
		"x-codex-primary-window-minutes":       "300",
		"x-codex-bengalfox-secondary-reset-at": "1794270000",
		"x-codex-credits-has-credits":          "true",
		"x-codex-credits-balance":              "12.50",
		"x-codex-rate-limit-reached-type":      "rate_limit_reached",
	}
	validCodex := []llm.Event{
		{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "r1", Model: "m", Format: llm.FormatOpenAIResponses, Headers: codex}},
		{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeRateLimit, Message: "limited", Headers: codex}},
	}
	if err := checkReplyRateLimitHeaders(validCodex); err != nil {
		t.Fatalf("valid Codex headers failed: %v", err)
	}

	invalidCases := []struct {
		name string
		evs  []llm.Event
	}{
		{
			name: "non-allowlisted cookie header on response.start",
			evs: []llm.Event{{
				Type:     llm.EventResponseStart,
				Response: &llm.ResponseInfo{ID: "r1", Headers: map[string]string{"set-cookie": "a=b"}},
			}},
		},
		{
			name: "org id header on error",
			evs: []llm.Event{{
				Type:  llm.EventError,
				Error: &llm.Error{Code: llm.CodeRateLimit, Headers: map[string]string{"anthropic-organization-id": "org_1"}},
			}},
		},
		{
			name: "response.headers on finish",
			evs: []llm.Event{{
				Type:     llm.EventFinish,
				Response: &llm.ResponseInfo{Headers: map[string]string{"x-ratelimit-limit-requests": "60"}},
			}},
		},
		{
			name: "error.headers on finish",
			evs: []llm.Event{{
				Type:  llm.EventFinish,
				Error: &llm.Error{Headers: map[string]string{"x-ratelimit-limit": "200"}},
			}},
		},
		{
			name: "Codex limit name, which is free text",
			evs: []llm.Event{{
				Type:     llm.EventResponseStart,
				Response: &llm.ResponseInfo{ID: "r1", Headers: map[string]string{"x-codex-limit-name": "GPT-6-Luna"}},
			}},
		},
		{
			name: "Codex promotion message on error",
			evs: []llm.Event{{
				Type:  llm.EventError,
				Error: &llm.Error{Code: llm.CodeRateLimit, Headers: map[string]string{"x-codex-promo-message": "Upgrade now"}},
			}},
		},
		{
			name: "Codex used percent holding a key",
			evs: []llm.Event{{
				Type:     llm.EventResponseStart,
				Response: &llm.ResponseInfo{ID: "r1", Headers: map[string]string{"x-codex-primary-used-percent": "sk-leaked"}},
			}},
		},
		{
			name: "Codex reached type that is no enum word",
			evs: []llm.Event{{
				Type:  llm.EventError,
				Error: &llm.Error{Code: llm.CodeRateLimit, Headers: map[string]string{"x-codex-rate-limit-reached-type": "anything"}},
			}},
		},
		{
			name: "CRLF injection in header value",
			evs: []llm.Event{{
				Type:     llm.EventResponseStart,
				Response: &llm.ResponseInfo{ID: "r1", Headers: map[string]string{"x-ratelimit-limit-requests": "60\r\nX-Evil: 1"}},
			}},
		},
	}
	for _, tc := range invalidCases {
		if err := checkReplyRateLimitHeaders(tc.evs); err == nil {
			t.Errorf("%s: checkReplyRateLimitHeaders returned nil, want error", tc.name)
		}
	}
}
