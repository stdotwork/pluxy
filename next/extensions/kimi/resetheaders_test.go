package main

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
)

func TestTooManyRequestsWaitsForTheDocumentedReset(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
		code string
		want int64
	}{
		{"rate limit", `{"error":{"message":"Try again later"}}`, llm.CodeRateLimit, 20_000},
		{"quota", `{"error":{"message":"You exceeded your current quota"}}`, llm.CodeQuota, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := http.Header{"X-Ratelimit-Remaining-Tokens": {"0"}, "X-Ratelimit-Reset-Tokens": {"20s"}}
			resp := &http.Response{StatusCode: 429, Status: "429 Too Many Requests", Header: h, Body: io.NopCloser(strings.NewReader(tc.body))}
			e := upstreamError(resp, "kimi-for-coding")
			if e.Code != tc.code || e.RetryAfterMS != tc.want {
				t.Errorf("code %q retry_after_ms %d, want %q %d", e.Code, e.RetryAfterMS, tc.code, tc.want)
			}
		})
	}
}
