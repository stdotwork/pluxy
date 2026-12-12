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
		{"429 that says the quota is spent", 429, `{"error":{"message":"You exceeded your current quota, please check your plan and billing details.","type":"engine_error"}}`, llm.CodeQuota, llm.ScopeModel, true},
		{"429 tokens per minute", 429, `{"error":{"message":"Your account is limited to 3 requests per minute","type":"engine_overloaded_error"}}`, llm.CodeRateLimit, llm.ScopeModel, true},
		{"429 whose quota word is in the type", 429, `{"error":{"message":"Try later","type":"exceeded_current_quota_error"}}`, llm.CodeQuota, llm.ScopeModel, true},
		{"429 whose text names a rate limit and a quota", 429, `{"error":{"message":"Rate limit on your quota","type":"x"}}`, llm.CodeRateLimit, llm.ScopeModel, true},
		{"429 with no hint stays a rate limit", 429, `{"error":{"message":"Try again later"}}`, llm.CodeRateLimit, llm.ScopeModel, true},
		{"429 whose message alone says quota", 429, `{"error":{"message":"quota reached"}}`, llm.CodeQuota, llm.ScopeModel, true},
		{"403 suspended account", 403, `{"error":{"message":"Your account has been suspended","type":"permission_error"}}`, llm.CodeAccountClosed, llm.ScopeCredential, true},
		{"402", 402, `{"error":{"message":"Payment required"}}`, llm.CodePermission, llm.ScopeCredential, true},
		{"400 the request caused", 400, `{"error":{"message":"Invalid billing address","type":"invalid_request_error"}}`, llm.CodeInvalidRequest, llm.ScopeRequest, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resp := &http.Response{StatusCode: tc.status, Status: http.StatusText(tc.status), Header: http.Header{}, Body: io.NopCloser(strings.NewReader(tc.body))}
			e := replyError(resp, "kimi-for-coding")
			if e.Code != tc.code || e.Scope != tc.scope || e.Retryable != tc.retryable {
				t.Errorf("code %q scope %q retryable %v, want %q on %q retryable %v", e.Code, e.Scope, e.Retryable, tc.code, tc.scope, tc.retryable)
			}
		})
	}
}
