package main

import (
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
)

func TestStatusErrorRules(t *testing.T) {
	for _, tc := range []struct {
		name      string
		status    int
		message   string
		code      string
		scope     string
		retryable bool
	}{
		{"429 that says the quota is spent", 429, "You exceeded your current quota, please check your plan and billing details.", llm.CodeQuota, llm.ScopeModel, true},
		{"429 requests per minute", 429, "Limit of 60 requests per minute reached", llm.CodeRateLimit, llm.ScopeModel, true},
		{"429 daily quota keeps its credential scope", 429, "Daily quota exhausted", llm.CodeQuota, llm.ScopeCredential, true},
		{"429 with no hint stays a rate limit", 429, "Try again later", llm.CodeRateLimit, llm.ScopeModel, true},
		{"402", 402, "Payment required", llm.CodePermission, llm.ScopeCredential, true},
		{"400 the request caused", 400, "Invalid billing address", llm.CodeInvalidRequest, llm.ScopeRequest, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := statusError(tc.status, tc.message, nil, "")
			if e.Code != tc.code || e.Scope != tc.scope || e.Retryable != tc.retryable {
				t.Errorf("code %q scope %q retryable %v, want %q on %q retryable %v", e.Code, e.Scope, e.Retryable, tc.code, tc.scope, tc.retryable)
			}
		})
	}
}
