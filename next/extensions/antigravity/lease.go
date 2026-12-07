package main

import (
	"context"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

type leaseData struct {
	ProjectID string `json:"project_id"`
}

func lease(_ context.Context, call sdk.LeaseCall) (*protocol.Credential, error) {
	c := call.Account.Credential
	if c == nil || c.Kind != protocol.CredentialOAuth {
		return sdk.CallOnly(c, nil)
	}
	project := readData(c).ProjectID
	if project == "" {
		return nil, &llm.Error{Code: llm.CodeUnsupported, Scope: llm.ScopeCredential,
			Message: "the account's login names no Google Cloud project, so its calls would be refused; log in again"}
	}
	return sdk.CallOnly(c, leaseData{ProjectID: project})
}
