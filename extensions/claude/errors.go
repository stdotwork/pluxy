package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/sdk"
	"github.com/stdotwork/pluxy/sdk/bounded"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

func replyError(resp *http.Response, model string, modelLevelCooling bool) *llm.Error {
	raw, _ := bounded.ReadAll(resp.Body, 1<<20)
	return sdk.StatusError(resp.StatusCode, resp.Header, raw, statusOptions(resp.StatusCode, model, modelLevelCooling))
}

func streamFailure(header http.Header, model string, modelLevelCooling bool) func(int, []byte) *llm.Error {
	return func(status int, body []byte) *llm.Error {
		e := sdk.StatusError(status, header, body, statusOptions(status, model, modelLevelCooling))
		if fastRefusal(e) {
			e.Scope = llm.ScopeRequest
		}
		return e
	}
}

func statusOptions(status int, model string, modelLevelCooling bool) sdk.StatusOptions {
	return sdk.StatusOptions{
		Model:  model,
		Format: llm.FormatAnthropicMessages,
		Refine: func(e *llm.Error, body sdk.StatusBody) {
			e.ProviderCode = anthropicErrorType(body.Raw)
			if e.Code == llm.CodeNotFound {
				e.Retryable = sdk.NamesModel(e.Message, model)
			}
			switch {
			case cloudflareChallenge(status, body.Header, body.Raw):
				e.Code, e.Scope, e.Retryable, e.Status = llm.CodeUnavailable, llm.ScopeCredential, true, http.StatusServiceUnavailable
				e.Message, e.RetryAfterMS = cloudflareChallengeMessage, 0
			case e.Code == llm.CodeInvalidRequest && creditBalanceTooLow(status, e.Message):
				e.Code, e.Scope, e.Retryable = llm.CodePermission, llm.ScopeCredential, true
			case status == http.StatusTooManyRequests && (e.Code == llm.CodeRateLimit || e.Code == llm.CodeQuota):
				refineRateLimit(e, body, model, modelLevelCooling)
			}
		},
	}
}

func refineRateLimit(e *llm.Error, body sdk.StatusBody, model string, modelLevelCooling bool) {
	var wait time.Duration
	e.Code, e.Scope, wait, e.QuotaWindowMinutes = rateLimit(body.Header, body.Raw, modelLevelCooling, time.Now())
	if model == "" && e.Scope == llm.ScopeModel {
		e.Scope = llm.ScopeCredential
	}
	if !(e.Code == llm.CodeQuota && e.Scope == llm.ScopeCredential) && fastCredits(body.Raw) {
		e.Scope = llm.ScopeRequest
	}
	e.RetryAfterMS = int64((wait + time.Millisecond - 1) / time.Millisecond)
	if e.Scope == llm.ScopeModel {
		e.LimitResetsAt = modelLimitReset(body.Header, time.Now())
	}
}

const claudeCodeOnlyMessage = "Anthropic refused this request: on a Claude subscription it serves only requests from Claude Code. " +
	"Send it from Claude Code, or use an Anthropic API key account for other tools."

func refineClaudeCodeOnly(cred *protocol.Credential, h http.Header, e *llm.Error) {
	if !claudeCodeOnlyRefusal(cred, h, e) {
		return
	}
	e.Code, e.Scope, e.Status, e.Retryable = llm.CodeInvalidRequest, llm.ScopeRequest, http.StatusBadRequest, false
	e.Message, e.RetryAfterMS, e.QuotaWindowMinutes = claudeCodeOnlyMessage, 0, 0
}

func claudeCodeOnlyRefusal(cred *protocol.Credential, h http.Header, e *llm.Error) bool {
	if cred == nil || !hasPlan(cred) || e.Status != http.StatusTooManyRequests || e.ProviderCode != "rate_limit_error" ||
		strings.TrimSpace(e.Message) != "Error" || h.Get("Retry-After") != "" {
		return false
	}
	for name := range h {
		if strings.HasPrefix(strings.ToLower(name), "anthropic-ratelimit-") {
			return false
		}
	}
	return true
}

const cloudflareChallengeMessage = "the provider's site answered with a Cloudflare challenge"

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

func creditBalanceTooLow(status int, msg string) bool {
	return status == http.StatusBadRequest && strings.HasPrefix(strings.ToLower(strings.TrimSpace(msg)), "your credit balance is too low")
}

func anthropicErrorType(raw []byte) string {
	var reply struct {
		Error struct {
			Type string `json:"type"`
		} `json:"error"`
	}
	_ = json.Unmarshal(raw, &reply)
	return reply.Error.Type
}
