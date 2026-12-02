package streamerror

import (
	"strings"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/sdk/limitkind"
)

// Classify sets e's code and scope from the type or code of an error that arrived inside a reply:
// the provider's own name for what went wrong. A name it does not know leaves e as it is.
func Classify(e *llm.Error, typ, code string) {
	for _, name := range []string{typ, code} {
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
