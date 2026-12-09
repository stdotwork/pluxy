package anthropicmessages

import (
	"errors"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
)

func TestErrorTypeDecidesTheCodeAndScope(t *testing.T) {
	for _, tc := range []struct {
		typ, message string
		code, scope  string
	}{
		{"invalid_request_error", "messages: text content blocks must be non-empty", llm.CodeInvalidRequest, llm.ScopeRequest},
		{"request_too_large", "Request exceeds the maximum allowed number of bytes", llm.CodeInvalidRequest, llm.ScopeRequest},
		{"authentication_error", "invalid x-api-key", llm.CodeAuth, llm.ScopeCredential},
		{"permission_error", "not allowed", llm.CodePermission, llm.ScopeCredential},
		{"billing_error", "billing issue", llm.CodePermission, llm.ScopeCredential},
		{"not_found_error", "model: nope", llm.CodeNotFound, llm.ScopeModel},
		{"rate_limit_error", "Number of request tokens has exceeded your per-minute rate limit", llm.CodeRateLimit, llm.ScopeModel},
		{"rate_limit_error", "Your credit balance is too low", llm.CodeQuota, llm.ScopeModel},
		{"overloaded_error", "Overloaded", llm.CodeUnavailable, llm.ScopeEndpoint},
		{"api_error", "Internal server error", llm.CodeUpstream, llm.ScopeEndpoint},
		{"new_kind_of_error", "something", llm.CodeUpstream, ""},
	} {
		t.Run(tc.typ+"/"+tc.message, func(t *testing.T) {
			frame := `{"type":"error","error":{"type":"` + tc.typ + `","message":"` + tc.message + `"}}`
			_, err := NewStreamDecoder().Decode([]byte(frame))
			var e *llm.Error
			if !errors.As(err, &e) || e.Code != tc.code || e.Scope != tc.scope || e.ProviderCode != tc.typ || e.Retryable {
				t.Fatalf("stream error = %+v, want %s on %q from %q, not retryable", e, tc.code, tc.scope, tc.typ)
			}
			_, err = DecodeResponse([]byte(frame), true)
			if !errors.As(err, &e) || e.Code != tc.code || e.Scope != tc.scope {
				t.Fatalf("response error = %+v, want %s on %q", e, tc.code, tc.scope)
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
			`{"type":"message_start","message":{"id":"m1","model":"claude-sonnet-4-6","usage":{"input_tokens":5}}}`,
			`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
			`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"hi"}}`,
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
