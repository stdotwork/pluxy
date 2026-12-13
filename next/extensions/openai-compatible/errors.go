package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/next/bounded"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/sdk"
)

const cloudflareChallengeMessage = "the provider's site answered with a Cloudflare challenge"

func replyError(resp *http.Response, model, format string) *llm.Error {
	raw, _ := bounded.ReadAll(resp.Body, 1<<20)
	return statusError(resp.StatusCode, resp.Header, raw, model, format)
}

func statusError(status int, header http.Header, raw []byte, model, format string) *llm.Error {
	return sdk.StatusError(status, header, raw, sdk.StatusOptions{
		Model:  model,
		Format: format,
		Refine: func(e *llm.Error, _ sdk.StatusBody) {
			if cloudflareChallenge(status, header, raw) {
				e.Code, e.Scope, e.Retryable, e.Status = llm.CodeUnavailable, llm.ScopeEndpoint, true, http.StatusServiceUnavailable
				e.Message = cloudflareChallengeMessage
				e.RetryAfterMS = sdk.RetryAfter(header.Get("Retry-After"), time.Now())
			}
		},
	})
}

func cloudflareChallenge(status int, h http.Header, body []byte) bool {
	if status >= 500 {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(h.Get("Cf-Mitigated")), "challenge") {
		return true
	}
	if json.Valid(body) {
		return false
	}
	text := strings.ToLower(string(body))
	for _, marker := range []string{"challenge-platform", "cf-mitigated", "cloudflare challenge"} {
		if strings.Contains(text, marker) {
			return true
		}
	}
	return strings.Contains(text, "just a moment") && strings.Contains(text, "cloudflare")
}
