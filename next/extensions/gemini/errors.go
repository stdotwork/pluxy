package main

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/next/bounded"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/sdk"
)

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
