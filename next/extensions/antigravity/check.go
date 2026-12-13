package main

import (
	"context"
	"net/http"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

func check(ctx context.Context, call sdk.CheckCall) (*protocol.CheckResult, error) {
	if c := call.Account.Credential; c != nil && c.Kind == protocol.CredentialOAuth && c.AccessToken == "" {
		return nil, &llm.Error{Code: llm.CodeUnsupported, Message: "the sign-in has no access token yet; core renews it for the next request", Scope: llm.ScopeCredential}
	}
	s, c, _, err := cloudAccount(call.Account, "only an Antigravity login can be checked")
	if err != nil {
		return nil, err
	}
	status, body, err := cloudCode(ctx, s.BaseURL+"/v1internal:loadCodeAssist", c.AccessToken, http.Header{"User-Agent": {s.UserAgent}},
		map[string]any{"metadata": map[string]any{"ideType": "ANTIGRAVITY"}})
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, quotaFailure(status, body)
	}
	if plan, _, ok := planOf(body); ok && plan != "" {
		return &protocol.CheckResult{Detail: "Cloud Code knows the sign-in (" + plan + " plan)"}, nil
	}
	return &protocol.CheckResult{Detail: "Cloud Code knows the sign-in"}, nil
}
