package main

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
)

func TestServiceUnavailableIsRetrySafe(t *testing.T) {
	resp := &http.Response{StatusCode: http.StatusServiceUnavailable, Status: "503 Service Unavailable",
		Header: http.Header{"Retry-After": {"7"}}, Body: io.NopCloser(strings.NewReader(`{"error":{"message":"overloaded"}}`))}
	e := replyError(resp, "m", "")
	if !e.Retryable {
		t.Errorf("503 not marked retryable: %+v", e)
	}
	if e.Code != llm.CodeUnavailable || e.Scope != llm.ScopeEndpoint {
		t.Errorf("code %q scope %q, want %q %q", e.Code, e.Scope, llm.CodeUnavailable, llm.ScopeEndpoint)
	}
	if e.RetryAfterMS != 7000 {
		t.Errorf("retry_after_ms = %d, want 7000", e.RetryAfterMS)
	}
}

func TestTooManyRequestsBlocksTheModel(t *testing.T) {
	for _, c := range []struct{ body, code string }{
		{`{"error":{"message":"Rate limit reached","type":"requests","code":"rate_limit_exceeded"}}`, llm.CodeRateLimit},
		{`{"error":{"message":"You exceeded your current quota","type":"insufficient_quota","code":"insufficient_quota"}}`, llm.CodeQuota},
	} {
		resp := &http.Response{StatusCode: http.StatusTooManyRequests, Status: "429 Too Many Requests",
			Header: http.Header{}, Body: io.NopCloser(strings.NewReader(c.body))}
		e := replyError(resp, "m", "")
		if e.Code != c.code || e.Scope != llm.ScopeModel || !e.Retryable {
			t.Errorf("%s: code %q scope %q retryable %v, want %q on the model, retryable", c.body, e.Code, e.Scope, e.Retryable, c.code)
		}
	}
}

func TestTooManyRequestsWithoutModelIsTheAccounts(t *testing.T) {
	resp := &http.Response{StatusCode: http.StatusTooManyRequests, Status: "429 Too Many Requests",
		Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"error":{"message":"Rate limit reached"}}`))}
	if e := replyError(resp, "", ""); e.Code != llm.CodeRateLimit || e.Scope != llm.ScopeCredential {
		t.Errorf("code %q scope %q, want a rate limit on the credential", e.Code, e.Scope)
	}
}

func TestTooManyRequestsWaitsForTheDocumentedReset(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
		code string
		want int64
	}{
		{"rate limit", `{"error":{"message":"Rate limit reached","type":"tokens","code":"rate_limit_exceeded"}}`, llm.CodeRateLimit, 20_000},
		{"quota", `{"error":{"message":"You exceeded your current quota","code":"insufficient_quota"}}`, llm.CodeQuota, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resp := &http.Response{
				StatusCode: http.StatusTooManyRequests,
				Status:     "429 Too Many Requests",
				Header:     http.Header{"X-Ratelimit-Remaining-Tokens": {"0"}, "X-Ratelimit-Reset-Tokens": {"20s"}},
				Body:       io.NopCloser(strings.NewReader(tc.body)),
			}
			e := replyError(resp, "gpt-4o", "")
			if e.Code != tc.code || e.RetryAfterMS != tc.want {
				t.Errorf("code=%q retry_after_ms=%d, want %q %d", e.Code, e.RetryAfterMS, tc.code, tc.want)
			}
		})
	}
}

func TestAFlaggedPromptFailsOnlyItsRequest(t *testing.T) {
	for _, c := range []struct{ name, body string }{
		{"moderation metadata", `{"error":{"code":403,"message":"Your chosen model requires moderation and your input was flagged","metadata":{"reasons":["violence"],"flagged_input":"how do I...","provider_name":"p","model_slug":"m"}}}`},
		{"guardrail block", `{"error":{"code":403,"message":"Request blocked by guardrail"}}`},
	} {
		resp := &http.Response{StatusCode: http.StatusForbidden, Status: "403 Forbidden", Header: http.Header{}, Body: io.NopCloser(strings.NewReader(c.body))}
		e := replyError(resp, "m", "")
		if e.Code != llm.CodeInvalidRequest || e.Scope != llm.ScopeRequest || e.Retryable {
			t.Errorf("%s: code %q scope %q retryable %v, want invalid_request on the request alone, not retryable", c.name, e.Code, e.Scope, e.Retryable)
		}
	}
	resp := &http.Response{StatusCode: http.StatusForbidden, Status: "403 Forbidden", Header: http.Header{},
		Body: io.NopCloser(strings.NewReader(`{"error":{"code":403,"message":"Your API key does not have permission to use the specified resource."}}`))}
	if e := replyError(resp, "m", ""); e.Code != llm.CodePermission || e.Scope != llm.ScopeCredential {
		t.Errorf("a plain 403: code %q scope %q, want permission on the credential", e.Code, e.Scope)
	}
}
