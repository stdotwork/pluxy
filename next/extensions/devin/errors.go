package main

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/sdk"
)

func statusError(status int, msg string, raw []byte, retryAfterHeader string) *llm.Error {
	if msg == "" {
		msg = fmt.Sprintf("Devin answered %d %s", status, http.StatusText(status))
	}
	header := http.Header{}
	if retryAfterHeader != "" {
		header.Set("Retry-After", retryAfterHeader)
	}
	return sdk.StatusError(status, header, raw, sdk.StatusOptions{
		Message: msg,
		Refine: func(e *llm.Error, _ sdk.StatusBody) {
			e.ProviderCode = ""
			switch e.Status {
			case statusCancelled:
				e.Code, e.Scope = llm.CodeCancelled, llm.ScopeRequest
			case http.StatusTooManyRequests:
				e.Scope = llm.ScopeModel
				if m := strings.ToLower(msg); strings.Contains(m, "quota") && strings.Contains(m, "exhausted") && containsAny(m, "daily", "weekly") {
					e.Code, e.Scope = llm.CodeQuota, llm.ScopeCredential
				}
			}
		},
	})
}
