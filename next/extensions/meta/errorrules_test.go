package main

import (
	"net/http"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/llm"
)

func TestUpstreamErrorRules(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	for _, tc := range []struct {
		name      string
		status    int
		body      string
		code      string
		scope     string
		retryable bool
	}{
		{"429 that says the quota is spent", 429, `{"error":{"message":"You exceeded your current quota, please check your plan and billing details.","type":"requests"}}`, llm.CodeQuota, llm.ScopeModel, true},
		{"429 requests per minute", 429, `{"error":{"message":"Limit of 60 requests per minute reached","type":"requests"}}`, llm.CodeRateLimit, llm.ScopeModel, true},
		{"429 with no hint stays a rate limit", 429, `{"error":{"message":"Try again later"}}`, llm.CodeRateLimit, llm.ScopeModel, true},
		{"402", 402, `{"error":{"message":"Payment required"}}`, llm.CodePermission, llm.ScopeCredential, true},
		{"400 the request caused", 400, `{"error":{"message":"Invalid billing address","type":"invalid_request_error"}}`, llm.CodeInvalidRequest, llm.ScopeRequest, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := upstreamError(tc.status, []byte(tc.body), http.Header{}, "muse-x", now)
			if e.Code != tc.code || e.Scope != tc.scope || e.Retryable != tc.retryable {
				t.Errorf("code %q scope %q retryable %v, want %q on %q retryable %v", e.Code, e.Scope, e.Retryable, tc.code, tc.scope, tc.retryable)
			}
		})
	}
}
