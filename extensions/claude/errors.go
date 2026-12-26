package main

import (
	"encoding/json"
	"net/http"
	"regexp"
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
			if says := whatToDo(status, e); says != "" {
				defer func() { e.Message = withAdvice(e.Message, says) }()
			}
			switch {
			case spendLimitReached(e.Message):
				e.Code, e.Scope, e.Retryable = llm.CodeQuota, llm.ScopeCredential, true
				e.RetryAfterMS, e.QuotaWindowMinutes = regainsAccess(e.Message, time.Now()), monthMinutes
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

const monthMinutes = 31 * 24 * 60

func spendLimitReached(msg string) bool {
	msg = strings.ToLower(msg)
	return strings.HasPrefix(msg, "you have reached your ") && strings.Contains(msg, "api usage limits")
}

var regainAt = regexp.MustCompile(`regain access on (\d{4}-\d{2}-\d{2}) at (\d{2}:\d{2}) UTC`)

func regainsAccess(msg string, now time.Time) int64 {
	m := regainAt.FindStringSubmatch(msg)
	if m == nil {
		return 0
	}
	at, err := time.Parse("2006-01-02 15:04", m[1]+" "+m[2])
	if err != nil {
		return 0
	}
	return max(at.Sub(now), 0).Milliseconds()
}

func withAdvice(msg, says string) string {
	msg = strings.TrimSpace(msg)
	switch {
	case msg == "Overloaded" || strings.HasPrefix(msg, "model: "):
		return says
	case msg != "" && !strings.HasSuffix(msg, "."):
		msg += "."
	}
	return strings.TrimSpace(msg + " " + says)
}

func whatToDo(status int, e *llm.Error) string {
	switch {
	case spendLimitReached(e.Message):
		return "To go on sooner, raise the limit in the Claude Console, or use another account."
	case e.Code == llm.CodePermission && strings.Contains(e.Message, "must have data retention enabled"):
		return "Turn it on in the Claude Console, or pick a model that does not need it, such as claude-opus-5-5."
	case status == http.StatusNotFound && strings.HasPrefix(e.Message, "model: "):
		return "Anthropic does not offer " + e.Message[len("model: "):] + " to this account. It may be retired, or the name may be wrong. Pick another model."
	case status == http.StatusPaymentRequired:
		return "Check the payment details in the Claude Console."
	case status == http.StatusForbidden && e.Message == "Request not allowed":
		return "Anthropic may not serve the country or network pluxy connects from."
	case e.ProviderCode == "overloaded_error" && e.Message == "Overloaded":
		return "Anthropic is overloaded right now. Try again in a moment, or use another model."
	}
	return ""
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
