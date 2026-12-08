package openaichat

import (
	"errors"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
)

func TestErrorTypeAndCodeDecideTheCodeAndScope(t *testing.T) {
	for _, tc := range []struct {
		name, errorObject string
		code, scope       string
	}{
		{"context length", `{"message":"This model's maximum context length is 8192 tokens","type":"invalid_request_error","code":"context_length_exceeded"}`, llm.CodeInvalidRequest, llm.ScopeRequest},
		{"invalid request", `{"message":"Invalid value","type":"invalid_request_error","code":null}`, llm.CodeInvalidRequest, llm.ScopeRequest},
		{"invalid_ code", `{"message":"bad image","code":"invalid_image"}`, llm.CodeInvalidRequest, llm.ScopeRequest},
		{"authentication", `{"message":"Incorrect API key","type":"authentication_error"}`, llm.CodeAuth, llm.ScopeCredential},
		{"permission", `{"message":"no access","type":"permission_error"}`, llm.CodePermission, llm.ScopeCredential},
		{"not found", `{"message":"no model","type":"not_found_error"}`, llm.CodeNotFound, llm.ScopeModel},
		{"rate limit", `{"message":"Rate limit reached for gpt-4o on tokens per min","type":"tokens","code":"rate_limit_exceeded"}`, llm.CodeRateLimit, llm.ScopeModel},
		{"insufficient quota", `{"message":"You exceeded your current quota","type":"insufficient_quota","code":"insufficient_quota"}`, llm.CodeQuota, llm.ScopeModel},
		{"server error", `{"message":"The server had an error","type":"server_error"}`, llm.CodeUpstream, llm.ScopeEndpoint},
		{"unknown", `{"message":"odd","type":"odd_error","code":"odd"}`, llm.CodeUpstream, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := NewStreamDecoder().Decode([]byte(`{"error":` + tc.errorObject + `}`))
			var e *llm.Error
			if !errors.As(err, &e) || e.Code != tc.code || e.Scope != tc.scope || e.Retryable {
				t.Fatalf("stream error = %+v, want %s on %q, not retryable", e, tc.code, tc.scope)
			}
			_, err = DecodeResponse([]byte(`{"error":` + tc.errorObject + `}`))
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
			`{"id":"c1","model":"gpt-4o","choices":[{"index":0,"delta":{"role":"assistant","content":"hi"}}]}`,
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
