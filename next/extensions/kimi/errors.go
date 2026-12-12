package main

import (
	"net/http"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/next/bounded"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/sdk"
	"github.com/stdotwork/pluxy/next/sdk/limitkind"
)

func replyError(resp *http.Response, model string) *llm.Error {
	raw, _ := bounded.ReadAll(resp.Body, 1<<20)
	return sdk.StatusError(resp.StatusCode, resp.Header, raw, sdk.StatusOptions{
		Model: model,
		Refine: func(e *llm.Error, body sdk.StatusBody) {
			if e.Status != http.StatusTooManyRequests || e.Code != llm.CodeRateLimit {
				return
			}
			typeOrCode := body.Type
			if typeOrCode == "" {
				typeOrCode = body.Code
			}
			kind := ""
			switch {
			case strings.Contains(strings.ToLower(typeOrCode), "quota"):
				kind = llm.CodeQuota
			case limitkind.Of(body.Code, body.Type, body.Message, string(raw)) == "" && strings.Contains(strings.ToLower(e.Message), "quota"):
				kind = llm.CodeQuota
			}
			if kind != "" {
				e.Code = kind
				e.RetryAfterMS = sdk.RateLimitRetryAfter(e.Code, resp.Header, time.Now())
			}
		},
	})
}
