package main

import (
	"io"
	"net/http"
	"strings"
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
		{"429 that says the quota is spent", 429, `{"error":{"message":"You exceeded your current quota, please check your plan and billing details.","type":"requests","code":null}}`, llm.CodeQuota, llm.ScopeModel, true},
		{"429 tokens per min", 429, `{"error":{"message":"Rate limit reached for gpt-4o in organization org-1 on tokens per min (TPM): Limit 30000","type":"tokens","code":"rate_limit_exceeded"}}`, llm.CodeRateLimit, llm.ScopeModel, true},
		{"429 insufficient_quota in the code while status is set", 429, `{"error":{"message":"Insufficient balance","status":"RESOURCE_EXHAUSTED","code":"insufficient_quota"}}`, llm.CodeQuota, llm.ScopeModel, true},
		{"429 insufficient_quota in the type", 429, `{"error":{"message":"Rate limit reached","type":"insufficient_quota"}}`, llm.CodeQuota, llm.ScopeModel, true},
		{"429 with no hint stays a rate limit", 429, `{"error":{"message":"Try again later"}}`, llm.CodeRateLimit, llm.ScopeModel, true},
		{"402", 402, `{"error":{"message":"Payment required"}}`, llm.CodePermission, llm.ScopeCredential, true},
		{"400 the request caused", 400, `{"error":{"message":"Invalid billing address","type":"invalid_request_error"}}`, llm.CodeInvalidRequest, llm.ScopeRequest, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resp := &http.Response{StatusCode: tc.status, Status: http.StatusText(tc.status), Header: http.Header{}, Body: io.NopCloser(strings.NewReader(tc.body))}
			e := replyError(resp, "m", "")
			if e.Code != tc.code || e.Scope != tc.scope || e.Retryable != tc.retryable {
				t.Errorf("code %q scope %q retryable %v, want %q on %q retryable %v", e.Code, e.Scope, e.Retryable, tc.code, tc.scope, tc.retryable)
			}
		})
	}
}
