package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/next/bounded"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/sdk"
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
