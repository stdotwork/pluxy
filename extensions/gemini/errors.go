package main

import (
	"cmp"
	"context"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/sdk"
	"github.com/stdotwork/pluxy/sdk/bounded"
	"github.com/stdotwork/pluxy/sdk/llm"
)

var freeTierLacks = regexp.MustCompile(`free_tier\w*, limit: 0\b`)

func replyError(ctx context.Context, resp *http.Response, model, token string) *llm.Error {
	raw, _ := bounded.ReadAll(resp.Body, 1<<20)
	return statusError(ctx, resp.StatusCode, resp.Header, raw, model, token)
}

func statusError(ctx context.Context, status int, header http.Header, raw []byte, model, token string) *llm.Error {
	now := time.Now()
	var secrets []string
	if token != "" {
		secrets = []string{token}
	}
	return sdk.StatusError(status, header, raw, sdk.StatusOptions{
		Model:   model,
		Now:     now,
		Secrets: secrets,
		Refine: func(e *llm.Error, b sdk.StatusBody) {
			parsed, hasParsed := parseGoogleError(raw)
			switch {
			case e.Code == llm.CodeAccountClosed:
			case status == http.StatusForbidden && parsed.hasReason("CONSUMER_SUSPENDED"):
				e.Code, e.Scope, e.Retryable = llm.CodeAccountClosed, llm.ScopeCredential, true
			case status == http.StatusBadRequest && (parsed.reason() == "API_KEY_INVALID" || strings.Contains(b.Message, "API key not valid")):
				e.Code, e.Scope, e.Retryable = llm.CodeAuth, llm.ScopeCredential, true
			case status == http.StatusForbidden && strings.Contains(b.Message, "reported as leaked"):
				e.Code, e.Scope, e.Retryable = llm.CodeAuth, llm.ScopeCredential, true
			case status == http.StatusForbidden && parsed.hasReason("SERVICE_DISABLED"):
				e.Message = strings.TrimSpace(e.Message) + " Testing the account in pluxy shows which project."
			case strings.Contains(b.Message, "User location is not supported"):
				e.Message = strings.TrimSpace(e.Message) + " Google does not offer the Gemini API in the country pluxy connects from. A Vertex AI account may work there."
			case status == http.StatusTooManyRequests && freeTierLacks.MatchString(b.Message):
				e.Code, e.Scope, e.Retryable = llm.CodePermission, llm.ScopeModel, true
				e.Message = "Google's free tier does not include " + cmp.Or(model, "this model") + ". Turn on billing for the key's project in Google AI Studio, or pick another model."
			case status == http.StatusTooManyRequests && e.Scope == llm.ScopeCredential:
			case status == http.StatusTooManyRequests:
				observeRateLimit(ctx, header, raw, &parsed, hasParsed, model, token, now)
				switch {
				case parsed.Error.Status == "RESOURCE_EXHAUSTED" && parsed.reason() == "QUOTA_EXHAUSTED":
					e.Code = llm.CodeQuota
				case parsed.reason() != "":
					e.Code = llm.CodeRateLimit
				}
				if parsed.daily() {
					e.Code, e.QuotaWindowMinutes = llm.CodeQuota, secondsPerDay/60
				}
				if e.RetryAfterMS == 0 {
					e.RetryAfterMS = parsed.retryDelay()
				}
				e.RetryAfterMS = parsed.untilReset(e.RetryAfterMS, now)
			}
		},
	})
}
