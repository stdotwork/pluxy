package main

import (
	"net/http"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
)

func TestUpstreamErrorRules(t *testing.T) {
	for _, tc := range []struct {
		name      string
		status    int
		body      string
		code      string
		scope     string
		retryable bool
	}{
		{"429 that says the quota is spent", 429, `{"code":"Too many","error":"You have run out of credits; check your billing"}`, llm.CodeQuota, llm.ScopeModel, true},
		{"429 requests per minute", 429, `{"code":"Too many requests","error":"Limit of 60 requests per minute reached"}`, llm.CodeRateLimit, llm.ScopeModel, true},
		{"429 with no hint stays a rate limit", 429, `{"error":"Try again later"}`, llm.CodeRateLimit, llm.ScopeModel, true},
		{"402", 402, `{"error":"Payment required"}`, llm.CodePermission, llm.ScopeCredential, true},
		{"400 the request caused", 400, `{"error":{"message":"Invalid billing address","type":"invalid_request_error"}}`, llm.CodeInvalidRequest, llm.ScopeRequest, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := errorFor(tc.status, http.Header{}, tc.body)
			if e.Code != tc.code || e.Scope != tc.scope || e.Retryable != tc.retryable {
				t.Errorf("code %q scope %q retryable %v, want %q on %q retryable %v", e.Code, e.Scope, e.Retryable, tc.code, tc.scope, tc.retryable)
			}
		})
	}
}

func TestPromptTooLongIsAContextOverflow(t *testing.T) {
	const msg = "This model's maximum prompt length is 131072 but the request contains 200000 tokens."
	for _, status := range []int{400, 413} {
		e := errorFor(status, http.Header{}, `{"code":"Client specified an invalid argument","error":"`+msg+`"}`)
		if e.ProviderCode != llm.ProviderContextLengthExceeded || e.Code != llm.CodeInvalidRequest || e.Scope != llm.ScopeRequest || e.Status != 400 || e.Retryable {
			t.Errorf("%d: %+v, want a request-scoped 400 context_length_exceeded", status, e)
		}
	}
}
