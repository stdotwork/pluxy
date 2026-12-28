package llm

import (
	"net/http"
	"slices"
	"strings"
)

// Refusal is what an upstream's refusal of a request says: its code, what it is about (Scope), and
// whether another account may take the request (Retryable). Status is the HTTP status it stands for
// when the upstream gave none. A refusal of this one request that another account may take, such as
// one for the credit it needs, has CodeUnsupported: core tries the next account and holds nothing
// against this one.
type Refusal struct {
	NamedError
	Retryable bool
}

var refusals = []struct {
	Refusal
	codes    []string
	statuses []int
	phrases  []string
}{
	{
		Refusal:  Refusal{NamedError{CodeAccountClosed, ScopeCredential, http.StatusUnauthorized}, true},
		codes:    []string{"account_deactivated"},
		statuses: []int{http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden},
		phrases: []string{
			"organization has been disabled",
			"account has been disabled",
			"account has been deactivated",
			"this account is deactivated",
			"your account has been suspended",
			"credential has been disabled",
			"user has been disabled",
			"account_deactivated",
		},
	},
	{
		Refusal:  Refusal{NamedError{CodePermission, ScopeModel, http.StatusForbidden}, true},
		statuses: []int{http.StatusForbidden},
		phrases: []string{
			"access to this model",
			"access to the model",
			"access to model ",
			"access to the requested model",
			"not allowed to sample from this model",
			"not allowed to use this model",
			"must be verified to use the model",
		},
	},
	{
		Refusal:  Refusal{NamedError{CodePermission, ScopeModel, http.StatusForbidden}, true},
		statuses: []int{http.StatusBadRequest},
		phrases:  []string{"model is not supported when using codex with a chatgpt account"},
	},
	{
		Refusal:  Refusal{NamedError{CodePermission, ScopeModel, http.StatusForbidden}, true},
		statuses: []int{http.StatusBadRequest, http.StatusForbidden},
		phrases:  []string{"workspace must have data retention enabled"},
	},
	{
		Refusal:  Refusal{NamedError{CodeUnsupported, ScopeCredential, http.StatusForbidden}, true},
		statuses: []int{http.StatusBadRequest, http.StatusForbidden},
		phrases:  []string{"must be verified to stream this model"},
	},
	{
		Refusal:  Refusal{NamedError{CodePermission, ScopeCredential, http.StatusForbidden}, true},
		statuses: []int{http.StatusBadRequest, http.StatusForbidden},
		phrases:  []string{"user location is not supported"},
	},
	{
		Refusal:  Refusal{NamedError{CodeAuth, ScopeCredential, http.StatusUnauthorized}, true},
		statuses: []int{http.StatusBadRequest},
		phrases:  []string{"incorrect api key provided"},
	},
	{
		Refusal:  Refusal{NamedError{CodeQuota, ScopeCredential, http.StatusTooManyRequests}, true},
		codes:    []string{"insufficient_quota", "billing_hard_limit_reached"},
		statuses: []int{http.StatusPaymentRequired, http.StatusTooManyRequests},
		phrases:  []string{"prepayment credits are depleted", "used all available credits or reached its monthly spending limit"},
	},
	{
		Refusal: Refusal{NamedError{CodeInvalidRequest, ScopeRequest, http.StatusForbidden}, false},
		codes: []string{
			"content_policy_violation",
			"image_content_policy_violation",
			"cyber_policy",
			"cyber_policy_violation",
			"bio_policy",
			"misalignment_policy_violation",
		},
	},
	{
		Refusal:  Refusal{NamedError{CodeUnsupported, ScopeCredential, http.StatusPaymentRequired}, true},
		statuses: []int{http.StatusPaymentRequired},
		phrases:  []string{"fewer max_tokens"},
	},
	{
		Refusal:  Refusal{NamedError{CodeUnsupported, ScopeCredential, http.StatusTooManyRequests}, true},
		statuses: []int{http.StatusTooManyRequests},
		phrases:  []string{"required for long context requests"},
	},
}

// RefusalOf reads what an upstream's refusal is about from the error's codes (its type, code and
// status, in any order) and its message, where the HTTP status alone does not say. A known code
// decides whatever the status is; a known phrase only on the statuses it is sent with, or when
// status is 0 because the upstream gave none. It returns false for a refusal it does not know,
// which the caller then classifies by its status.
func RefusalOf(status int, message string, codes ...string) (Refusal, bool) {
	for _, r := range refusals {
		if len(r.codes) != 0 && slices.ContainsFunc(codes, func(code string) bool { return slices.Contains(r.codes, normalName(code)) }) {
			return r.Refusal, true
		}
	}
	message = strings.ToLower(message)
	for _, r := range refusals {
		if (status == 0 || slices.Contains(r.statuses, status)) &&
			slices.ContainsFunc(r.phrases, func(phrase string) bool { return strings.Contains(message, phrase) }) {
			return r.Refusal, true
		}
	}
	return Refusal{}, false
}
