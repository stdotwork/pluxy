package streamerror

import (
	"cmp"
	"fmt"
	"strings"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/sdk/limitkind"
)

func Unfinished(usage *llm.Usage) *llm.Error {
	return &llm.Error{
		Code:    llm.CodeUpstream,
		Scope:   llm.ScopeRequest,
		Message: "upstream stream ended before the reply finished",
		Usage:   usage,
	}
}

func Classify(e *llm.Error, typ, code string) {
	for _, name := range []string{code, typ} {
		if c, scope, ok := byName(strings.ToLower(strings.TrimSpace(name))); ok {
			e.Code, e.Scope = c, scope
			if c == llm.CodeRateLimit && limitkind.Of(e.Message) == llm.CodeQuota {
				e.Code = llm.CodeQuota
			}
			return
		}
	}
}

func byName(name string) (code, scope string, ok bool) {
	switch {
	case name == "invalid_api_key", name == "invalid_token", name == "invalid_authentication":
		return llm.CodeAuth, llm.ScopeCredential, true
	case name == "account_deactivated":
		return llm.CodeAccountClosed, llm.ScopeCredential, true
	case name == "invalid_request_error", name == "request_too_large", name == "context_length_exceeded",
		strings.HasPrefix(name, "invalid_"):
		return llm.CodeInvalidRequest, llm.ScopeRequest, true
	case name == "authentication_error":
		return llm.CodeAuth, llm.ScopeCredential, true
	case name == "permission_error", name == "billing_error":
		return llm.CodePermission, llm.ScopeCredential, true
	case name == "not_found_error":
		return llm.CodeNotFound, llm.ScopeModel, true
	case name == "rate_limit_error", name == "rate_limit_exceeded":
		return llm.CodeRateLimit, llm.ScopeModel, true
	case name == "insufficient_quota":
		return llm.CodeQuota, llm.ScopeModel, true
	case name == "overloaded_error":
		return llm.CodeUnavailable, llm.ScopeEndpoint, true
	case name == "api_error", name == "server_error":
		return llm.CodeUpstream, llm.ScopeEndpoint, true
	}
	return "", "", false
}

type Held struct {
	Limit int
	bytes int
}

func (h *Held) Keep(n int) *llm.Error {
	limit := cmp.Or(h.Limit, llm.MaxNonStreamedReplyBytes)
	if h.bytes+n > limit {
		return &llm.Error{
			Code:    llm.CodeUpstream,
			Message: fmt.Sprintf("the upstream stream held more than %d MiB of text that could not be sent yet, the limit for a streamed reply", limit>>20),
		}
	}
	h.bytes += n
	return nil
}

func (h *Held) Release(n int) { h.bytes -= n }
