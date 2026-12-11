package main

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
)

func TestUpstreamErrorRules(t *testing.T) {
	const billing = "You exceeded your current quota, please check your plan and billing details."
	quotaFailure := func(id string) string {
		return `{"@type":"type.googleapis.com/google.rpc.QuotaFailure","violations":[{"quotaMetric":"generativelanguage.googleapis.com/generate_content_free_tier_requests","quotaId":"` + id + `"}]}`
	}
	for _, tc := range []struct {
		name      string
		status    int
		body      string
		code      string
		scope     string
		retryable bool
	}{
		{"429 per minute quotaId", 429, `{"error":{"code":429,"message":"` + billing + `","status":"RESOURCE_EXHAUSTED","details":[` + quotaFailure("GenerateRequestsPerMinutePerProjectPerModel-FreeTier") + `]}}`, llm.CodeRateLimit, llm.ScopeModel, true},
		{"429 per day quotaId", 429, `{"error":{"code":429,"message":"` + billing + `","status":"RESOURCE_EXHAUSTED","details":[` + quotaFailure("GenerateRequestsPerDayPerProjectPerModel-FreeTier") + `]}}`, llm.CodeQuota, llm.ScopeModel, true},
		{"429 reason RATE_LIMIT_EXCEEDED beats the text", 429, `{"error":{"code":429,"message":"daily limit","status":"RESOURCE_EXHAUSTED","details":[{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"RATE_LIMIT_EXCEEDED"}]}}`, llm.CodeRateLimit, llm.ScopeModel, true},
		{"429 with no hint stays a rate limit", 429, `{"error":{"code":429,"message":"Resource has been exhausted (e.g. check quota).","status":"RESOURCE_EXHAUSTED"}}`, llm.CodeRateLimit, llm.ScopeModel, true},
		{"402", 402, `{"error":{"code":402,"message":"Payment required","status":"FAILED_PRECONDITION"}}`, llm.CodePermission, llm.ScopeCredential, true},
		{"400 the request caused", 400, `{"error":{"code":400,"message":"Billing is not enabled for this field","status":"INVALID_ARGUMENT"}}`, llm.CodeInvalidRequest, llm.ScopeRequest, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resp := &http.Response{StatusCode: tc.status, Status: http.StatusText(tc.status), Header: http.Header{}, Body: io.NopCloser(strings.NewReader(tc.body))}
			e := replyError(context.Background(), resp, "gemini-2.5-pro", "")
			if e.Code != tc.code || e.Scope != tc.scope || e.Retryable != tc.retryable {
				t.Errorf("code %q scope %q retryable %v, want %q on %q retryable %v", e.Code, e.Scope, e.Retryable, tc.code, tc.scope, tc.retryable)
			}
		})
	}
}
