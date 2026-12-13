package main

import (
	"net/http"
	"strings"

	"github.com/stdotwork/pluxy/next/bounded"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/sdk"
)

const freeUsageCooldownMS = 24 * 60 * 60 * 1000

const spendingLimitCode = "personal-team-blocked:spending-limit"

var policyCodes = map[string]bool{
	"content_policy_violation":       true,
	"image_content_policy_violation": true,
	"cyber_policy":                   true,
	"cyber_policy_violation":         true,
	"bio_policy":                     true,
	"misalignment_policy_violation":  true,
}

func replyError(resp *http.Response, model string) *llm.Error {
	raw, _ := bounded.ReadAll(resp.Body, 1<<20)
	return statusError(resp.StatusCode, resp.Header, raw, model)
}

func statusError(status int, header http.Header, raw []byte, model string) *llm.Error {
	return sdk.StatusError(status, header, raw, sdk.StatusOptions{
		Model:  model,
		Format: llm.FormatOpenAIResponses,
		Refine: func(e *llm.Error, b sdk.StatusBody) {
			for _, c := range []string{b.Type, b.Code, b.Status} {
				if classifyingCode(c) {
					e.ProviderCode = c
					break
				}
			}
			lower := strings.ToLower(string(raw))
			switch {
			case status == http.StatusForbidden && badCredentials(lower):
				e.Code, e.Scope, e.Retryable = llm.CodeAuth, llm.ScopeCredential, true
			case (status == http.StatusForbidden || status == http.StatusPaymentRequired) && outOfCredits(e):
				e.Code, e.Scope, e.Retryable = llm.CodeQuota, llm.ScopeCredential, true
			case status == http.StatusForbidden && e.Code != llm.CodeAccountClosed && refusesContent(e):
				e.Code, e.Scope, e.Retryable = llm.CodeInvalidRequest, llm.ScopeRequest, false
			case status == http.StatusUpgradeRequired:
				e.Code, e.Scope, e.Retryable, e.Status = llm.CodeUnsupported, llm.ScopeCredential, true, http.StatusBadGateway
				e.Message = "the upstream wants a newer Grok CLI client version; set the account's client_version setting to the version of a current Grok CLI"
			case status == http.StatusTooManyRequests && freeUsageUsedUp(lower):
				e.Code, e.RetryAfterMS = llm.CodeQuota, freeUsageCooldownMS
			}
			if strings.EqualFold(strings.TrimSpace(header.Get("x-should-retry")), "false") {
				switch {
				case status >= 500:
					e.Scope, e.Retryable = llm.ScopeRequest, false
				case status == http.StatusTooManyRequests && e.Code == llm.CodeRateLimit:
					e.Retryable = false
				}
			}
		},
	})
}

func streamStatus(status int, raw []byte) int {
	if status != http.StatusBadGateway {
		return status
	}
	b := sdk.ReadStatusBody(raw)
	e := &llm.Error{Message: b.Message}
	for _, c := range []string{b.Type, b.Code, b.Status} {
		if classifyingCode(c) {
			e.ProviderCode = c
			break
		}
	}
	switch {
	case outOfCredits(e):
		return http.StatusPaymentRequired
	case refusesContent(e), badCredentials(strings.ToLower(string(raw))):
		return http.StatusForbidden
	}
	return status
}

func outOfCredits(e *llm.Error) bool {
	return strings.EqualFold(strings.TrimSpace(e.ProviderCode), spendingLimitCode) ||
		strings.Contains(strings.ToLower(e.Message), "[wke="+spendingLimitCode+"]")
}

func classifyingCode(code string) bool {
	c := strings.ToLower(strings.TrimSpace(code))
	return c == spendingLimitCode || policyCodes[c]
}

func refusesContent(e *llm.Error) bool {
	if policyCodes[strings.ToLower(strings.TrimSpace(e.ProviderCode))] {
		return true
	}
	msg := strings.ToLower(e.Message)
	for _, w := range []string{"suspend", "banned", "deactivat", "blocked", "credentials", "spending"} {
		if strings.Contains(msg, w) {
			return false
		}
	}
	return strings.Contains(msg, "content violates usage guidelines") || strings.Contains(msg, "failed check: safety_check_type_")
}

func badCredentials(lower string) bool {
	return strings.Contains(lower, "bad-credentials") || strings.Contains(lower, "access token could not be validated")
}

func freeUsageUsedUp(lower string) bool {
	return strings.Contains(lower, "free-usage-exhausted") || strings.Contains(lower, "included free usage")
}
