package main

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
)

func TestUpstreamErrorCloudflareChallenge(t *testing.T) {
	const page = `<!DOCTYPE html><html><head><title>Just a moment...</title></head><body>Enable JavaScript and cookies to continue. Cloudflare</body></html>`
	for _, tc := range []struct {
		name       string
		status     int
		header     http.Header
		body       string
		challenge  bool
		retryAfter int64
	}{
		{"403 challenge page", 403, nil, page, true, 0},
		{"403 with the cf-mitigated header", 403, http.Header{"Cf-Mitigated": {"challenge"}}, `<html></html>`, true, 0},
		{"403 challenge page with Retry-After", 403, http.Header{"Retry-After": {"7"}}, page, true, 7000},
		{"429 challenge page", 429, nil, `<script src="/cdn-cgi/challenge-platform/h/b/orchestrate/jsch/v1"></script>`, true, 0},
		{"403 JSON error", 403, nil, `{"error":{"message":"Forbidden","type":"permission_error"}}`, false, 0},
		{"403 JSON error that mentions the words", 403, nil, `{"error":{"message":"Just a moment: cloudflare is slow"}}`, false, 0},
		{"403 plain text", 403, nil, `Forbidden`, false, 0},
		{"503 with the header", 503, http.Header{"Cf-Mitigated": {"challenge"}}, `challenge-platform`, false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := tc.header
			if h == nil {
				h = http.Header{}
			}
			resp := &http.Response{StatusCode: tc.status, Status: http.StatusText(tc.status), Header: h, Body: io.NopCloser(strings.NewReader(tc.body))}
			e := replyError(resp, "m", "")
			if !tc.challenge {
				if e.Message == cloudflareChallengeMessage || (tc.status == 403 && (e.Code != llm.CodePermission || e.Scope != llm.ScopeCredential)) {
					t.Errorf("not a challenge, got %+v", e)
				}
				return
			}
			if e.Code != llm.CodeUnavailable || e.Scope != llm.ScopeEndpoint || !e.Retryable || e.Status != 503 || e.Message != cloudflareChallengeMessage || e.RetryAfterMS != tc.retryAfter {
				t.Errorf("got %+v, want a retryable endpoint-scoped unavailable error, retry after %d ms", e, tc.retryAfter)
			}
		})
	}
}
