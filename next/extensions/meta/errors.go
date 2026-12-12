package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/next/format/openairesponses"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/sdk"
)

func replyError(status int, raw []byte, header http.Header, model string, now time.Time) *llm.Error {
	return sdk.StatusError(status, header, raw, statusOptions(model, now))
}

func relay(ctx context.Context, body io.Reader, out sdk.EventSender, model string) error {
	return sdk.RelayStream(ctx, body, out, openairesponses.NewStreamDecoder(), sdk.StreamFailures(statusOptions(model, time.Time{})))
}

func statusOptions(model string, now time.Time) sdk.StatusOptions {
	if now.IsZero() {
		now = time.Now()
	}
	return sdk.StatusOptions{
		Model: model,
		Now:   now,
		Refine: func(e *llm.Error, body sdk.StatusBody) {
			parsed := parseError(body.Raw)
			resetMS := int64(0)
			if parsed.Error.ResetsAt > 0 {
				if d := time.Unix(parsed.Error.ResetsAt, 0).Sub(now); d > 0 {
					resetMS = d.Milliseconds()
				}
			}
			switch e.Status {
			case http.StatusNotFound:
				e.RetryAfterMS = resetMS
				if e.RetryAfterMS == 0 {
					e.RetryAfterMS = notFoundCooldownMS
				}
			case http.StatusTooManyRequests:
				code := ""
				if parsed.Error.Code != nil {
					code = fmt.Sprint(parsed.Error.Code)
				}
				if subscriptionQuota(parsed, code) {
					e.Code, e.Scope = llm.CodeQuota, llm.ScopeCredential
					e.RetryAfterMS = sdk.RateLimitRetryAfter(e.Code, body.Header, now)
				}
				if resetMS > 0 {
					e.RetryAfterMS = resetMS
				}
			}
		},
	}
}

type metaError struct {
	Error struct {
		Message  string `json:"message"`
		Type     string `json:"type"`
		Code     any    `json:"code"`
		ResetsAt int64  `json:"resets_at"`
	}
}

func parseError(raw []byte) metaError {
	var top struct {
		Code  any             `json:"code"`
		Error json.RawMessage `json:"error"`
	}
	var p metaError
	_ = json.Unmarshal(raw, &top)
	if json.Unmarshal(top.Error, &p.Error) != nil {
		_ = json.Unmarshal(top.Error, &p.Error.Message)
	}
	if p.Error.Code == nil {
		p.Error.Code = top.Code
	}
	return p
}

func subscriptionQuota(p metaError, code string) bool {
	msg, code := strings.ToLower(p.Error.Message), strings.ToLower(code)
	if strings.Contains(msg, "subscription quota") || strings.Contains(msg, "quota exhausted") {
		return true
	}
	return (code == "rate_limit_exceeded" || strings.Contains(code, "quota")) && p.Error.ResetsAt > 0
}
