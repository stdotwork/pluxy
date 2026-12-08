package main

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/next/bounded"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/sdk"
	"github.com/stdotwork/pluxy/next/wirecase"
)

func asLLMError(err error) *llm.Error {
	var e *llm.Error
	if errors.As(err, &e) {
		return e
	}
	return nil
}

type googleError struct {
	Error struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Status  string `json:"status"`
		Details []struct {
			Type       string            `json:"@type"`
			Reason     string            `json:"reason"`
			RetryDelay string            `json:"retryDelay"`
			Metadata   map[string]string `json:"metadata"`
		} `json:"details"`
	} `json:"error"`
}

func (g *googleError) reason() string {
	for _, d := range g.Error.Details {
		if d.Reason != "" {
			return d.Reason
		}
	}
	return ""
}

var afterSeconds = regexp.MustCompile(`after\s+((?:\d+h)?(?:\d+m)?(?:\d+(?:\.\d+)?s))`)

func (g *googleError) retryDelay() int64 {
	return min(g.parsedDelay(), sdk.MaxRetryAfter.Milliseconds())
}

func (g *googleError) parsedDelay() int64 {
	for _, d := range g.Error.Details {
		if dur, err := time.ParseDuration(d.RetryDelay); d.RetryDelay != "" && err == nil && dur > 0 {
			return dur.Milliseconds()
		}
	}
	for _, d := range g.Error.Details {
		if v := d.Metadata["quotaResetDelay"]; v != "" {
			if dur, err := time.ParseDuration(v); err == nil && dur > 0 {
				return dur.Milliseconds()
			}
		}
	}
	if m := afterSeconds.FindStringSubmatch(strings.ToLower(g.Error.Message)); m != nil {
		if dur, err := time.ParseDuration(m[1]); err == nil && dur > 0 {
			return dur.Milliseconds()
		}
	}
	return 0
}

const longWait = 5 * time.Minute

func upstreamError(resp *http.Response, model string) *llm.Error {
	raw, _ := bounded.ReadAll(resp.Body, 1<<20)
	return sdk.StatusError(resp.StatusCode, resp.Header, raw, statusOptions(model))
}

func statusOptions(model string) sdk.StatusOptions {
	return sdk.StatusOptions{
		Model: model,
		Refine: func(e *llm.Error, body sdk.StatusBody) {
			var parsed googleError
			_ = json.Unmarshal(body.Raw, &parsed)
			if accountBlocked(e, &parsed) {
				return
			}
			switch e.Code {
			case llm.CodeNotFound:
				e.Retryable = model != ""
			case llm.CodeRateLimit, llm.CodeQuota:
				textQuota := e.Code == llm.CodeQuota && parsed.reason() == ""
				e.Code = llm.CodeRateLimit
				e.Scope = llm.ScopeModel
				if parsed.reason() == "INSUFFICIENT_G1_CREDITS_BALANCE" {
					e.Scope = llm.ScopeCredential
				}
				if e.RetryAfterMS == 0 {
					e.RetryAfterMS = parsed.retryDelay()
				}
				if textQuota || quotaUsedUp(&parsed, body.Raw, e.RetryAfterMS) {
					e.Code = llm.CodeQuota
				}
			}
		},
	}
}

var (
	overloadPause    = 250 * time.Millisecond
	maxOverloadPause = 5 * time.Second
)

func retryOnSameAccount(err error) (time.Duration, bool) {
	e := asLLMError(err)
	if e == nil || e.Code != llm.CodeUnavailable || e.Status != http.StatusServiceUnavailable {
		return 0, false
	}
	wait := overloadPause
	if e.RetryAfterMS > 0 {
		wait = time.Duration(e.RetryAfterMS) * time.Millisecond
	}
	return wait, wait <= maxOverloadPause
}

func retiredModel(model, replacement string) *llm.Error {
	msg := fmt.Sprintf("Antigravity retired model %q", model)
	if replacement != "" {
		msg += fmt.Sprintf("; use %q instead", replacement)
	}
	return &llm.Error{Code: llm.CodeUnsupported, Status: http.StatusNotFound, Scope: llm.ScopeCredential, Retryable: true, Message: msg}
}

var termsReasons = []string{"TOS_VIOLATION", "TOS_VIOLATION_CONTACT_SUPPORT", "WORKSPACE_TOS_VIOLATION_CONTACT_SUPPORT"}

func accountBlocked(e *llm.Error, g *googleError) bool {
	for _, d := range g.Error.Details {
		switch {
		case slices.Contains(termsReasons, d.Reason):
			e.Code, e.Scope, e.Retryable = llm.CodeAccountClosed, llm.ScopeCredential, true
			e.Message = withLink(e.Message, "appeal", d.Metadata["appeal_url"])
		case d.Reason == "VALIDATION_REQUIRED":
			e.Code, e.Scope, e.Retryable = llm.CodePermission, llm.ScopeCredential, true
			e.Message = verifyMessage(cmp.Or(d.Metadata["validation_error_message"], e.Message), d.Metadata)
		default:
			continue
		}
		e.ProviderCode = d.Reason
		return true
	}
	return false
}

const verifyHint = "open Antigravity signed in to this account to verify it"

func verifyMessage(text string, meta map[string]string) string {
	text = strings.TrimSpace(text)
	if u, err := url.Parse(meta["validation_url"]); err == nil && u.RawQuery == "" && u.Fragment == "" {
		if m := withLink(text, "verify", meta["validation_url"]); m != text {
			return m
		}
	}
	if m := withLink(text, "learn more", meta["validation_learn_more_url"]); m != text {
		return m
	}
	return text + " (" + verifyHint + ")"
}

const (
	maxReasonWithLink = 250
	minReasonText     = 40
)

func withLink(text, label, link string) string {
	text = strings.TrimSpace(text)
	link = strings.TrimSpace(link)
	if u, err := url.Parse(link); err != nil || u.Host == "" || !wirecase.HasScheme(link, "https") || strings.ContainsAny(link, " \t\r\n") {
		return text
	}
	tail := " (" + label + ": " + link + ")"
	room := maxReasonWithLink - len([]rune(tail))
	if room < minReasonText {
		return text
	}
	if len([]rune(text)) > room {
		text = string([]rune(text)[:room-3]) + "..."
	}
	return text + tail
}

func quotaUsedUp(g *googleError, raw []byte, waitMS int64) bool {
	if !strings.EqualFold(g.Error.Status, "RESOURCE_EXHAUSTED") {
		return false
	}
	switch g.reason() {
	case "QUOTA_EXHAUSTED", "INSUFFICIENT_G1_CREDITS_BALANCE":
		return true
	case "RATE_LIMIT_EXCEEDED":
		return waitMS >= longWait.Milliseconds()
	case "":
		low := strings.ToLower(string(raw))
		return strings.Contains(low, "quota_exhausted") || strings.Contains(low, "quota exhausted")
	}
	return false
}
