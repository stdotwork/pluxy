package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/sdk"
	"github.com/stdotwork/pluxy/sdk/bounded"
	"github.com/stdotwork/pluxy/sdk/llm"
)

type codexError struct {
	Type            string `json:"type"`
	Code            any    `json:"code"`
	Message         string `json:"message"`
	ResetsAt        int64  `json:"resets_at"`
	ResetsInSeconds int64  `json:"resets_in_seconds"`
}

func (c codexError) code() string {
	if s, ok := c.Code.(string); ok {
		return s
	}
	return ""
}

func errorObject(raw []byte) codexError {
	var b struct {
		codexError
		Error    *codexError `json:"error"`
		Response *struct {
			Error *codexError `json:"error"`
		} `json:"response"`
		Detail json.RawMessage `json:"detail"`
	}
	_ = json.Unmarshal(raw, &b)
	switch {
	case b.Error != nil:
		return *b.Error
	case b.Response != nil && b.Response.Error != nil:
		return *b.Response.Error
	}
	top := b.codexError
	d := detailObject(b.Detail)
	if top.Message == "" {
		top.Message = d.Message
	}
	if top.Code == nil {
		top.Code = d.Code
	}
	if top.Type == "" {
		top.Type = d.Type
	}
	return top
}

func detailObject(raw json.RawMessage) codexError {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return codexError{Message: text}
	}
	var obj codexError
	_ = json.Unmarshal(raw, &obj)
	return obj
}

func replyError(resp *http.Response, model string, modelLevelCooling bool) *llm.Error {
	raw, _ := bounded.ReadAll(resp.Body, 1<<20)
	return statusError(resp.StatusCode, resp.Header, raw, model, modelLevelCooling)
}

func statusError(status int, header http.Header, raw []byte, model string, modelLevelCooling bool) *llm.Error {
	ce := errorObject(raw)
	return sdk.StatusError(status, header, raw, sdk.StatusOptions{
		Model:   model,
		Format:  llm.FormatOpenAIResponses,
		Message: ce.Message,
		Refine: func(e *llm.Error, _ sdk.StatusBody) {
			e.ProviderCode = ce.code()
			if e.ProviderCode == "" {
				e.ProviderCode = ce.Type
			}
			if status == http.StatusPaymentRequired && ce.Message == "" && e.ProviderCode != "" {
				e.Message = sdk.UpstreamText(e.ProviderCode)
			}
			switch {
			case cloudflareChallenge(status, header, raw):
				e.Code, e.Scope, e.Retryable, e.Status = llm.CodeUnavailable, llm.ScopeCredential, true, http.StatusServiceUnavailable
				e.Message, e.RetryAfterMS = cloudflareChallengeMessage, 0
			case ce.Type == "usage_limit_reached":
				limit := activeLimit(header)
				e.Code, e.Scope, e.Retryable, e.Status = llm.CodeQuota, llm.ScopeCredential, true, http.StatusTooManyRequests
				if model != "" && (modelLevelCooling || limit != sharedLimit) {
					e.Scope = llm.ScopeModel
				}
				e.RetryAfterMS = resetMS(ce, e.Code, header)
				var windowReset int64
				e.QuotaWindowMinutes, windowReset = exhaustedWindow(header, limitHeaderFamily(limit), time.Now())
				if e.RetryAfterMS == 0 {
					e.RetryAfterMS = windowReset
				}
			case e.ProviderCode == creditBalanceExhausted:
				e.Code, e.Scope, e.Retryable = llm.CodeQuota, llm.ScopeCredential, true
				e.RetryAfterMS = resetMS(ce, e.Code, header)
			case capacityRefusal(raw):
				e.Code, e.Scope, e.Retryable, e.Status = llm.CodeRateLimit, llm.ScopeModel, true, http.StatusTooManyRequests
				e.RetryAfterMS = sdk.RateLimitRetryAfter(e.Code, header, time.Now())
			case e.Code == llm.CodeAccountClosed:
			case status >= 400 && isAccountClosed(status, ce):
				e.Code, e.Scope, e.Retryable = llm.CodeAccountClosed, llm.ScopeCredential, true
			case e.Code == llm.CodeNotFound:
				e.Retryable = e.Retryable || e.ProviderCode == "model_not_found"
			case status == http.StatusTooManyRequests:
				if e.ProviderCode == "insufficient_quota" {
					e.Code = llm.CodeQuota
				}
				e.RetryAfterMS = resetMS(ce, e.Code, header)
			}
		},
	})
}

func failedFirst(events []llm.Event, err error) error {
	var e *llm.Error
	if errors.As(err, &e) && len(e.Raw) == 0 && len(events) > 0 && events[0].Type == llm.EventResponseStart {
		e.Raw = events[0].Raw
	}
	return err
}

func classify(err error, model string, modelLevelCooling bool, limit string) error {
	var e *llm.Error
	if !errors.As(err, &e) || len(e.Raw) == 0 {
		return err
	}
	ce := errorObject(e.Raw)
	code := ce.code()
	switch {
	case ce.Type == "usage_limit_reached" || code == "usage_limit_reached":
		e.Code, e.Scope, e.Status, e.Retryable = llm.CodeQuota, llm.ScopeCredential, http.StatusTooManyRequests, true
		if model != "" && (modelLevelCooling || limit != "" && limit != sharedLimit) {
			e.Scope = llm.ScopeModel
		}
		e.RetryAfterMS = resetMS(ce, e.Code, nil)
	case code == creditBalanceExhausted:
		e.Code, e.Scope, e.Retryable = llm.CodeQuota, llm.ScopeCredential, true
		e.RetryAfterMS = resetMS(ce, e.Code, nil)
	case code == "context_length_exceeded" || ce.Type == "context_length_exceeded":
		e.Code, e.Scope, e.Status = llm.CodeInvalidRequest, llm.ScopeRequest, http.StatusBadRequest
	case capacityRefusal(e.Raw):
		e.Code, e.Scope, e.Status = llm.CodeRateLimit, llm.ScopeModel, http.StatusTooManyRequests
	case insufficientQuota(ce):
		e.Code, e.Scope, e.Status = llm.CodeQuota, llm.ScopeCredential, http.StatusTooManyRequests
	case overloaded(ce):
		e.Code, e.Scope, e.Status = llm.CodeUnavailable, llm.ScopeEndpoint, http.StatusServiceUnavailable
	case rateLimited(ce):
		e.RetryAfterMS = resetMS(ce, llm.CodeRateLimit, nil)
		e.Code, e.Scope, e.Status = llm.CodeRateLimit, llm.ScopeModel, http.StatusTooManyRequests
	case isAccountClosed(e.Status, ce):
		e.Code, e.Scope, e.Retryable = llm.CodeAccountClosed, llm.ScopeCredential, true
		if e.Status < 400 || e.Status > 599 {
			e.Status = http.StatusForbidden
		}
	case ce.Type == "invalid_request_error":
		e.Code, e.Scope, e.Status = llm.CodeInvalidRequest, llm.ScopeRequest, http.StatusBadRequest
	}
	return e
}

func isContent(ev llm.Event) bool {
	return !sdk.StartOfReply(ev)
}

func refusedBeforeContent(err error) bool {
	var e *llm.Error
	if !errors.As(err, &e) || !refusedToRun(e) {
		return false
	}
	e.Retryable = true
	return true
}

func afterOutput(err error) error {
	var e *llm.Error
	if errors.As(err, &e) {
		e.Retryable = false
	}
	return err
}

func refusedToRun(e *llm.Error) bool {
	if e.Code == llm.CodeInvalidRequest || len(e.Raw) == 0 {
		return false
	}
	ce := errorObject(e.Raw)
	code := ce.code()
	return capacityRefusal(e.Raw) || rateLimited(ce) || overloaded(ce) || insufficientQuota(ce) ||
		ce.Type == "usage_limit_reached" || code == "usage_limit_reached" || code == creditBalanceExhausted
}

func rateLimited(ce codexError) bool {
	return ce.code() == "rate_limit_exceeded" || ce.Type == "rate_limit_error"
}

func overloaded(ce codexError) bool {
	return ce.code() == "server_is_overloaded" || ce.code() == "slow_down"
}

func insufficientQuota(ce codexError) bool {
	return ce.code() == "insufficient_quota" || ce.Type == "insufficient_quota"
}

func capacityRefusal(raw []byte) bool {
	var b struct {
		codexError
		Error *codexError `json:"error"`
		Body  *struct {
			Error *codexError `json:"error"`
		} `json:"body"`
		Response *struct {
			Error *codexError `json:"error"`
		} `json:"response"`
	}
	_ = json.Unmarshal(raw, &b)
	var objs []codexError
	if b.Error != nil {
		objs = append(objs, *b.Error)
	}
	objs = append(objs, b.codexError)
	if b.Body != nil && b.Body.Error != nil {
		objs = append(objs, *b.Body.Error)
	}
	if b.Response != nil && b.Response.Error != nil {
		objs = append(objs, *b.Response.Error)
	}
	var rateLimitTyped, atCapacity, namesModel, namesModelCode bool
	for _, o := range objs {
		switch strings.ToLower(strings.TrimSpace(o.code())) {
		case "":
		case "turn_rate_limit_exceeded", "model_at_capacity", "model_is_at_capacity":
			return true
		default:
			return false
		}
		rateLimitTyped = rateLimitTyped || strings.EqualFold(strings.TrimSpace(o.Type), "rate_limit_error")
		msg := strings.ToLower(o.Message)
		atCapacity = atCapacity || strings.Contains(msg, "at capacity")
		namesModel = namesModel || strings.Contains(msg, "model")
		namesModelCode = namesModelCode || strings.Contains(msg, "model_at_capacity") || strings.Contains(msg, "model_is_at_capacity")
	}
	return namesModelCode || atCapacity && (rateLimitTyped || namesModel)
}

func resetMS(ce codexError, code string, h http.Header) int64 {
	if ce.ResetsAt > 0 {
		if d := time.Until(time.Unix(ce.ResetsAt, 0)); d > 0 {
			return d.Milliseconds()
		}
	}
	if ce.ResetsInSeconds > 0 {
		return ce.ResetsInSeconds * 1000
	}
	if ms := sdk.RateLimitRetryAfter(code, h, time.Now()); ms > 0 || code != llm.CodeRateLimit {
		return ms
	}
	return waitInText(ce.Message)
}

var waitText = regexp.MustCompile(`(?i)\btry again in\s*((?:\d+(?:\.\d+)?(?:h|ms|m|s))+|\d+(?:\.\d+)?\s*(?:ms|s|seconds?))\b`)

var durationUnits = strings.NewReplacer(" ", "", "seconds", "s", "second", "s")

func waitInText(message string) int64 {
	m := waitText.FindStringSubmatch(message)
	if m == nil {
		return 0
	}
	d, err := time.ParseDuration(durationUnits.Replace(strings.ToLower(m[1])))
	if err != nil || d <= 0 || d > sdk.MaxRetryAfter {
		return 0
	}
	return (d + time.Millisecond - 1).Milliseconds()
}

func exhaustedWindow(h http.Header, family string, now time.Time) (minutes, resetMS int64) {
	num := func(name string) (float64, bool) {
		v, err := strconv.ParseFloat(strings.TrimSpace(h.Get(name)), 64)
		return v, err == nil
	}
	at := float64(now.UnixMilli()) / 1000
	var best, bestReset float64
	var explicit bool
	for _, slot := range []string{"primary", "secondary"} {
		prefix := family + "-" + slot + "-"
		used, okUsed := num(prefix + "used-percent")
		length, okLength := num(prefix + "window-minutes")
		if !okUsed || used < 100 || !okLength || length <= 0 {
			continue
		}
		reset, told := num(prefix + "reset-at")
		if !told {
			var after float64
			if after, told = num(prefix + "reset-after-seconds"); told {
				reset = at + after
			} else {
				reset = at + length*60
			}
		}
		if best == 0 || reset > bestReset {
			best, bestReset, explicit = length, reset, told
		}
	}
	if explicit && bestReset > at {
		resetMS = int64((bestReset - at) * 1000)
	}
	return int64(best), resetMS
}

const (
	creditBalanceExhausted     = "credit_balance_exhausted"
	cloudflareChallengeMessage = "the provider's site answered with a Cloudflare challenge"
	sharedLimit                = "codex"
)

func activeLimit(h http.Header) string {
	limit := strings.ToLower(strings.TrimSpace(h.Get("X-Codex-Active-Limit")))
	if limit == "" {
		return sharedLimit
	}
	return limit
}

func limitHeaderFamily(limit string) string {
	return "x-" + strings.ReplaceAll(limit, "_", "-")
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

func isAccountClosed(status int, ce codexError) bool {
	code := strings.ToLower(strings.TrimSpace(ce.code()))
	typ := strings.ToLower(strings.TrimSpace(ce.Type))
	if code == "account_deactivated" || typ == "account_deactivated" {
		return true
	}
	if status != 0 && status != http.StatusBadRequest && status != http.StatusUnauthorized && status != http.StatusForbidden {
		return false
	}
	m := strings.ToLower(ce.Message)
	for _, s := range []string{
		"account_deactivated",
		"account has been deactivated",
		"this account is deactivated",
		"account has been disabled",
		"your account has been suspended",
		"organization has been disabled",
	} {
		if strings.Contains(m, s) {
			return true
		}
	}
	return false
}
