package main

import (
	"net/http"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
)

func resetHeaders() http.Header {
	return http.Header{"X-Ratelimit-Remaining-Tokens": {"0"}, "X-Ratelimit-Reset-Tokens": {"20s"}}
}

func TestTooManyRequestsWaitsForTheDocumentedReset(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
		code string
		want int64
	}{
		{"rate limit", `{"error":"Try again later"}`, llm.CodeRateLimit, 20_000},
		{"quota", `{"code":"Too many","error":"You have run out of credits; check your billing"}`, llm.CodeQuota, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := errorFor(429, resetHeaders(), tc.body)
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
