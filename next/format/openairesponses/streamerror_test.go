package openairesponses

import (
	"errors"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
)

func TestErrorCodeDecidesTheCodeAndScope(t *testing.T) {
	for _, tc := range []struct {
		name, code, message string
		wantCode, wantScope string
	}{
		{"invalid prompt", "invalid_prompt", "Invalid prompt: flagged", llm.CodeInvalidRequest, llm.ScopeRequest},
		{"invalid image", "invalid_image", "bad image", llm.CodeInvalidRequest, llm.ScopeRequest},
		{"context length", "context_length_exceeded", "too long", llm.CodeInvalidRequest, llm.ScopeRequest},
		{"rate limit", "rate_limit_exceeded", "Rate limit reached for gpt-5 on tokens per min", llm.CodeRateLimit, llm.ScopeModel},
		{"rate limit that names billing", "rate_limit_exceeded", "Your credit balance is too low", llm.CodeQuota, llm.ScopeModel},
		{"insufficient quota", "insufficient_quota", "You exceeded your current quota", llm.CodeQuota, llm.ScopeModel},
		{"server error", "server_error", "The server had an error", llm.CodeUpstream, llm.ScopeEndpoint},
		{"unknown", "vector_store_timeout", "timed out", llm.CodeUpstream, ""},
	} {
		t.Run("response.failed/"+tc.name, func(t *testing.T) {
			frame := `{"type":"response.failed","response":{"id":"r","status":"failed","error":{"code":"` + tc.code + `","message":"` + tc.message + `"}}}`
			_, err := NewStreamDecoder().Decode([]byte(frame))
			var e *llm.Error
			if !errors.As(err, &e) || e.Code != tc.wantCode || e.Scope != tc.wantScope || e.Retryable || e.ProviderCode != tc.code {
				t.Fatalf("response.failed = %+v, want %s on %q from %q", e, tc.wantCode, tc.wantScope, tc.code)
			}
		})
		t.Run("error event/"+tc.name, func(t *testing.T) {
			frame := `{"type":"error","code":"` + tc.code + `","message":"` + tc.message + `"}`
			_, err := NewStreamDecoder().Decode([]byte(frame))
			var e *llm.Error
			if !errors.As(err, &e) || e.Code != tc.wantCode || e.Scope != tc.wantScope || e.Retryable || e.ProviderCode != tc.code {
				t.Fatalf("error event = %+v, want %s on %q from %q", e, tc.wantCode, tc.wantScope, tc.code)
			}
		})
	}
	t.Run("error event without a code stays an endpoint upstream error", func(t *testing.T) {
		_, err := NewStreamDecoder().Decode([]byte(`{"type":"error","message":"boom"}`))
		var e *llm.Error
		if !errors.As(err, &e) || e.Code != llm.CodeUpstream || e.Scope != "" {
			t.Fatalf("error = %+v", e)
		}
	})
}
