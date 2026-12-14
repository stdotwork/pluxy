package streamerror

import (
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
)

func TestUnfinished(t *testing.T) {
	in := int64(7)
	usage := &llm.Usage{InputTokens: &in}
	e := Unfinished(usage)
	if e.Code != llm.CodeUpstream || e.Scope != llm.ScopeRequest || e.Retryable || e.Usage != usage ||
		e.Message != "upstream stream ended before the reply finished" {
		t.Fatalf("Unfinished = %+v, want code=%s scope=%s retryable=false usage=%p", e, llm.CodeUpstream, llm.ScopeRequest, usage)
	}
}

func TestClassify(t *testing.T) {
	for _, tc := range []struct {
		name, typ, code, message string
		wantCode, wantScope      string
	}{
		{"anthropic invalid_request_error", "invalid_request_error", "", "", llm.CodeInvalidRequest, llm.ScopeRequest},
		{"anthropic request_too_large", "request_too_large", "", "", llm.CodeInvalidRequest, llm.ScopeRequest},
		{"openai context_length_exceeded", "invalid_request_error", "context_length_exceeded", "", llm.CodeInvalidRequest, llm.ScopeRequest},
		{"context_length_exceeded alone", "", "context_length_exceeded", "", llm.CodeInvalidRequest, llm.ScopeRequest},
		{"invalid_ prefix", "", "invalid_prompt", "", llm.CodeInvalidRequest, llm.ScopeRequest},
		{"invalid_image", "", "invalid_image", "", llm.CodeInvalidRequest, llm.ScopeRequest},
		{"openai invalid_api_key under a request type", "invalid_request_error", "invalid_api_key", "Incorrect API key provided", llm.CodeAuth, llm.ScopeCredential},
		{"invalid_token", "", "invalid_token", "", llm.CodeAuth, llm.ScopeCredential},
		{"account_deactivated", "invalid_request_error", "account_deactivated", "", llm.CodeAccountClosed, llm.ScopeCredential},
		{"authentication_error", "authentication_error", "", "", llm.CodeAuth, llm.ScopeCredential},
		{"permission_error", "permission_error", "", "", llm.CodePermission, llm.ScopeCredential},
		{"billing_error", "billing_error", "", "", llm.CodePermission, llm.ScopeCredential},
		{"not_found_error", "not_found_error", "", "", llm.CodeNotFound, llm.ScopeModel},
		{"rate_limit_error", "rate_limit_error", "", "Number of request tokens has exceeded your per-minute rate limit", llm.CodeRateLimit, llm.ScopeModel},
		{"rate_limit_exceeded code", "requests", "rate_limit_exceeded", "Rate limit reached for gpt-4o", llm.CodeRateLimit, llm.ScopeModel},
		{"rate limit whose text names billing", "rate_limit_error", "", "Your credit balance is too low", llm.CodeQuota, llm.ScopeModel},
		{"insufficient_quota", "insufficient_quota", "insufficient_quota", "", llm.CodeQuota, llm.ScopeModel},
		{"overloaded_error", "overloaded_error", "", "", llm.CodeUnavailable, llm.ScopeEndpoint},
		{"server_is_overloaded", "", "server_is_overloaded", "", llm.CodeUnavailable, llm.ScopeEndpoint},
		{"slow_down", "", "slow_down", "", llm.CodeUnavailable, llm.ScopeEndpoint},
		{"usage_limit_reached", "usage_limit_reached", "", "", llm.CodeQuota, llm.ScopeModel},
		{"conflict_error", "conflict_error", "", "", llm.CodeInvalidRequest, llm.ScopeRequest},
		{"timeout_error", "timeout_error", "", "", llm.CodeUpstream, llm.ScopeEndpoint},
		{"api_error", "api_error", "", "", llm.CodeUpstream, llm.ScopeEndpoint},
		{"server_error", "", "server_error", "", llm.CodeUpstream, llm.ScopeEndpoint},
		{"unknown stays as it was", "something_else", "weird", "", llm.CodeUpstream, ""},
		{"empty stays as it was", "", "", "", llm.CodeUpstream, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := &llm.Error{Code: llm.CodeUpstream, Message: tc.message}
			Classify(e, tc.typ, tc.code)
			if e.Code != tc.wantCode || e.Scope != tc.wantScope {
				t.Errorf("Classify(%q, %q) = %s/%s, want %s/%s", tc.typ, tc.code, e.Code, e.Scope, tc.wantCode, tc.wantScope)
			}
		})
	}
}

func TestHeldLimitDefaultsToTheReplyLimit(t *testing.T) {
	var h Held
	if e := h.Keep(llm.MaxNonStreamedReplyBytes); e != nil {
		t.Fatalf("Keep(the reply limit) = %v, want nil", e)
	}
	e := h.Keep(1)
	if e == nil || e.Code != llm.CodeUpstream || e.Message != "the upstream stream held more than 128 MiB of text that could not be sent yet, the limit for a streamed reply" {
		t.Fatalf("Keep past the reply limit = %+v", e)
	}
	h.Release(1)
	if e := h.Keep(1); e != nil {
		t.Fatalf("Keep after Release = %v, want nil", e)
	}
}
