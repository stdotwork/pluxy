package llm

import (
	"net/http"
	"slices"
	"strings"
)

// Refusal is what an upstream's refusal of a request says: its code, what it is about (Scope), and
// whether another account may take the request (Retryable). Status is the HTTP status it stands for
// when the upstream gave none.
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
		},
	},
}

// RefusalOf reads what an upstream's refusal is about from the error's codes (its type, code and
// status, in any order) and its message, where the HTTP status alone does not say. A known code
// decides whatever the status is; a known phrase only on the statuses it is sent with, or when
// status is 0 because the upstream gave none. It returns false for a refusal it does not know,
// which the caller then classifies by its status.
func RefusalOf(status int, message string, codes ...string) (Refusal, bool) {
	message = strings.ToLower(message)
	for _, r := range refusals {
		if slices.ContainsFunc(codes, func(code string) bool { return slices.Contains(r.codes, normalName(code)) }) {
			return r.Refusal, true
		}
		if (status == 0 || slices.Contains(r.statuses, status)) &&
			slices.ContainsFunc(r.phrases, func(phrase string) bool { return strings.Contains(message, phrase) }) {
			return r.Refusal, true
		}
	}
	return Refusal{}, false
}
