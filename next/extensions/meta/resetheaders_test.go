package main

import (
	"net/http"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/llm"
)

func resetHeaders() http.Header {
	return http.Header{"X-Ratelimit-Remaining-Tokens": {"0"}, "X-Ratelimit-Reset-Tokens": {"20s"}}
}

func TestTooManyRequestsWaitsForTheDocumentedReset(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	for _, tc := range []struct {
		name string
		body string
		code string
		want int64
	}{
		{"rate limit", `{"error":{"message":"Try again later"}}`, llm.CodeRateLimit, 20_000},
		{"quota", `{"error":{"message":"You exceeded your current quota, please check your plan and billing details."}}`, llm.CodeQuota, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := upstreamError(429, []byte(tc.body), resetHeaders(), "muse-x", now)
			if e.Code != tc.code || e.RetryAfterMS != tc.want {
				t.Errorf("code %q retry_after_ms %d, want %q %d", e.Code, e.RetryAfterMS, tc.code, tc.want)
			}
		})
	}
}

func TestLoginRateLimitWaitsForTheDocumentedReset(t *testing.T) {
	e := loginFailure(429, []byte(`{"error":"slow_down"}`), resetHeaders())
	if e.Code != llm.CodeRateLimit || e.RetryAfterMS != 20_000 {
		t.Errorf("code %q retry_after_ms %d, want %q 20000", e.Code, e.RetryAfterMS, llm.CodeRateLimit)
	}
}

func TestKeyEndpointRateLimitWaitsForTheDocumentedReset(t *testing.T) {
	e := quotaError(429, resetHeaders())
	if e.Code != llm.CodeRateLimit || e.RetryAfterMS != 20_000 {
		t.Errorf("code %q retry_after_ms %d, want %q 20000", e.Code, e.RetryAfterMS, llm.CodeRateLimit)
	}
}
