package sdk

import "github.com/stdotwork/pluxy/next/llm"

const NoPlanQuotaMessage = "an API key has no plan usage to report"

// NoPlanQuota is the error a quota reader returns for an API key account of a provider whose
// usage is tied to a login, so every provider words it the same.
func NoPlanQuota() *llm.Error {
	return &llm.Error{Code: llm.CodeUnsupported, Message: NoPlanQuotaMessage, Scope: llm.ScopeCredential}
}
