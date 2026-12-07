package main

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

func lease(_ context.Context, call sdk.LeaseCall) (*protocol.Credential, error) {
	c := call.Account.Credential
	if c == nil {
		return sdk.CallOnly(nil, nil)
	}
	calls := &protocol.Credential{Kind: c.Kind, ExpiresAt: c.ExpiresAt}
	var data any
	switch c.Kind {
	case protocol.CredentialOAuth:
		calls.AccessToken = c.AccessToken
		var d credentialData
		_ = json.Unmarshal(c.Data, &d)
		data = d
	case protocol.CredentialAPIKey:
		calls.APIKey = c.APIKey
	default:
		return nil, notLeasable("this kind of credential cannot be leased")
	}
	if strings.HasPrefix(calls.AccessToken, "dca:") || strings.HasPrefix(calls.APIKey, "dca:") {
		return nil, notLeasable("a dca: login token renews the sign-in, so it cannot be leased")
	}
	return sdk.CallOnly(calls, data)
}

func notLeasable(msg string) *llm.Error {
	return &llm.Error{Code: llm.CodeUnsupported, Scope: llm.ScopeCredential, Message: msg}
}
