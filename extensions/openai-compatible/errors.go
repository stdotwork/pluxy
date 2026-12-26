package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/sdk"
	"github.com/stdotwork/pluxy/sdk/bounded"
	"github.com/stdotwork/pluxy/sdk/llm"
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
			switch {
			case cloudflareChallenge(status, header, raw):
				e.Code, e.Scope, e.Retryable, e.Status = llm.CodeUnavailable, llm.ScopeEndpoint, true, http.StatusServiceUnavailable
				e.Message = cloudflareChallengeMessage
				e.RetryAfterMS = sdk.RetryAfter(header.Get("Retry-After"), time.Now())
			case status == http.StatusTooManyRequests && e.Code == llm.CodeQuota && model != "":
				e.Scope = llm.ScopeModel
			case status == http.StatusForbidden && flaggedRequest(raw, e.Message):
				e.Code, e.Scope, e.Retryable = llm.CodeInvalidRequest, llm.ScopeRequest, false
			}
		},
	})
}

func flaggedRequest(raw []byte, message string) bool {
	var body struct {
		Error struct {
			Metadata struct {
				Reasons      []string `json:"reasons"`
				FlaggedInput *string  `json:"flagged_input"`
			} `json:"metadata"`
		} `json:"error"`
	}
	if json.Unmarshal(raw, &body) == nil && (len(body.Error.Metadata.Reasons) > 0 || body.Error.Metadata.FlaggedInput != nil) {
		return true
	}
	m := strings.ToLower(message)
	return strings.Contains(m, "flagged") || strings.Contains(m, "moderation") || strings.Contains(m, "guardrail")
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
