package llm

import (
	"net/http"
	"strings"
)

type NamedError struct {
	Code   string
	Scope  string
	Status int
}

var namedErrors = map[string]NamedError{
	"invalid_api_key":         {CodeAuth, ScopeCredential, http.StatusUnauthorized},
	"invalid_token":           {CodeAuth, ScopeCredential, http.StatusUnauthorized},
	"invalid_authentication":  {CodeAuth, ScopeCredential, http.StatusUnauthorized},
	"authentication_error":    {CodeAuth, ScopeCredential, http.StatusUnauthorized},
	"billing_error":           {CodePermission, ScopeCredential, http.StatusPaymentRequired},
	"permission_error":        {CodePermission, ScopeCredential, http.StatusForbidden},
	"not_found_error":         {CodeNotFound, ScopeModel, http.StatusNotFound},
	"conflict_error":          {CodeInvalidRequest, ScopeRequest, http.StatusConflict},
	"request_too_large":       {CodeInvalidRequest, ScopeRequest, http.StatusRequestEntityTooLarge},
	"invalid_request_error":   {CodeInvalidRequest, ScopeRequest, http.StatusBadRequest},
	"context_length_exceeded": {CodeInvalidRequest, ScopeRequest, http.StatusBadRequest},
	"rate_limit_error":        {CodeRateLimit, ScopeModel, http.StatusTooManyRequests},
	"rate_limit_exceeded":     {CodeRateLimit, ScopeModel, http.StatusTooManyRequests},
	"insufficient_quota":      {CodeQuota, ScopeModel, http.StatusTooManyRequests},
	"usage_limit_reached":     {CodeQuota, ScopeModel, http.StatusTooManyRequests},
	"api_error":               {CodeUpstream, ScopeEndpoint, http.StatusInternalServerError},
	"server_error":            {CodeUpstream, ScopeEndpoint, http.StatusInternalServerError},
	"timeout_error":           {CodeUpstream, ScopeEndpoint, http.StatusGatewayTimeout},
	"overloaded_error":        {CodeUnavailable, ScopeEndpoint, 529},
	"server_is_overloaded":    {CodeUnavailable, ScopeEndpoint, http.StatusServiceUnavailable},
	"slow_down":               {CodeUnavailable, ScopeEndpoint, http.StatusServiceUnavailable},
}

// ErrorNamed reports what an upstream's error code or type, such as "overloaded_error" or
// "rate_limit_exceeded", says about the error: its code, scope and the HTTP status it stands for.
// It matches the whole name, ignoring case and surrounding space.
func ErrorNamed(name string) (NamedError, bool) {
	if n, ok := namedErrors[normalName(name)]; ok {
		return n, true
	}
	r, ok := RefusalOf(0, "", name)
	return r.NamedError, ok
}

// ErrorNamedInvalid reports whether name is one of the "invalid_..." codes upstreams use for a
// request they refuse, which ErrorNamed does not list one by one.
func ErrorNamedInvalid(name string) bool {
	return strings.HasPrefix(normalName(name), "invalid_")
}

func normalName(name string) string { return strings.ToLower(strings.TrimSpace(name)) }
