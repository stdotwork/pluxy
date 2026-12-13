package main

import (
	"context"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

func check(ctx context.Context, call sdk.CheckCall) (*protocol.CheckResult, error) {
	if c := call.Account.Credential; c != nil && c.Kind == protocol.CredentialOAuth && c.AccessToken == "" {
		return nil, &llm.Error{Code: llm.CodeUnsupported, Message: "the sign-in has no access token yet; core renews it for the next request", Scope: llm.ScopeCredential}
	}
	ctx, s, a, err := accountFor(ctx, call.Account)
	if err != nil {
		return nil, err
	}
	switch {
	case a.siwc:
		return nil, &llm.Error{Code: llm.CodeUnsupported, Message: "a Sign in with ChatGPT (SIWC) account has no call that checks it without a generation", Scope: llm.ScopeCredential}
	case !a.subscription:
		return nil, &llm.Error{Code: llm.CodeUnsupported, Message: "only a ChatGPT sign-in is checked; an API key is not", Scope: llm.ScopeCredential}
	}
	_, u, err := readUsage(ctx, usageBase(s), s, a)
	if err != nil {
		return nil, err
	}
	if u.PlanType != "" {
		return &protocol.CheckResult{Detail: "ChatGPT reads the account's usage (" + u.PlanType + " plan)"}, nil
	}
	return &protocol.CheckResult{Detail: "ChatGPT reads the account's usage"}, nil
}
