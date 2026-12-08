package geminigenerate

import (
	"errors"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
)

func TestResourceExhaustedSplitsQuotaFromRateLimit(t *testing.T) {
	const billing = "You exceeded your current quota, please check your plan and billing details."
	violation := func(id string) string {
		return `{"@type":"type.googleapis.com/google.rpc.QuotaFailure","violations":[{"quotaMetric":"generativelanguage.googleapis.com/generate_content_free_tier_requests","quotaId":"` + id + `"}]}`
	}
	info := func(reason string) string {
		return `{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"` + reason + `"}`
	}
	for _, tc := range []struct {
		name, status, message, details string
		code, scope                    string
	}{
		{"per minute quotaId", "RESOURCE_EXHAUSTED", billing, violation("GenerateRequestsPerMinutePerProjectPerModel-FreeTier"), llm.CodeRateLimit, llm.ScopeModel},
		{"per day quotaId", "RESOURCE_EXHAUSTED", billing, violation("GenerateRequestsPerDayPerProjectPerModel-FreeTier"), llm.CodeQuota, llm.ScopeModel},
		{"reason QUOTA_EXHAUSTED", "RESOURCE_EXHAUSTED", "Quota exceeded", info("QUOTA_EXHAUSTED"), llm.CodeQuota, llm.ScopeModel},
		{"reason RATE_LIMIT_EXCEEDED beats the text", "RESOURCE_EXHAUSTED", "daily limit", info("RATE_LIMIT_EXCEEDED"), llm.CodeRateLimit, llm.ScopeModel},
		{"no reason, no text", "RESOURCE_EXHAUSTED", "Resource has been exhausted (e.g. check quota).", "", llm.CodeRateLimit, llm.ScopeModel},
		{"another status is untouched", "UNAVAILABLE", "per day", "", llm.CodeUnavailable, llm.ScopeEndpoint},
	} {
		t.Run(tc.name, func(t *testing.T) {
			details := ""
			if tc.details != "" {
				details = `,"details":[` + tc.details + `]`
			}
			body := `{"error":{"code":429,"message":"` + tc.message + `","status":"` + tc.status + `"` + details + `}}`
			_, err := DecodeResponse([]byte(body))
			var e *llm.Error
			if !errors.As(err, &e) || e.Code != tc.code || e.Scope != tc.scope {
				t.Fatalf("response error = %+v, want %s on %q", e, tc.code, tc.scope)
			}
			_, err = NewStreamDecoder().Decode([]byte(body))
			if !errors.As(err, &e) || e.Code != tc.code || e.Scope != tc.scope {
				t.Fatalf("stream error = %+v, want %s on %q", e, tc.code, tc.scope)
			}
		})
	}
}

func TestUnfinishedStreamIsRequestScoped(t *testing.T) {
	for _, tc := range []struct {
		name   string
		frames []string
	}{
		{"no frames", nil},
		{"after delta", []string{
			`{"candidates":[{"content":{"parts":[{"text":"hi"}]},"index":0}]}`,
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := NewStreamDecoder()
			for _, f := range tc.frames {
				if _, err := d.Decode([]byte(f)); err != nil {
					t.Fatalf("Decode(%s): %v", f, err)
				}
			}
			_, err := d.Close()
			var e *llm.Error
			if !errors.As(err, &e) || e.Code != llm.CodeUpstream || e.Scope != llm.ScopeRequest || e.Retryable {
				t.Fatalf("Close() = %+v, want %s on %q, not retryable", e, llm.CodeUpstream, llm.ScopeRequest)
			}
		})
	}
}
