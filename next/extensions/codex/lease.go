package main

import (
	"context"
	"encoding/json"

	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

type leaseData struct {
	IDToken   string `json:"id_token,omitempty"`
	AccountID string `json:"account_id,omitempty"`
	SIWC      bool   `json:"siwc,omitempty"`
}

func lease(_ context.Context, call sdk.LeaseCall) (*protocol.Credential, error) {
	c := call.Account.Credential
	if c == nil || c.Kind != protocol.CredentialOAuth {
		return sdk.CallOnly(c, nil)
	}
	var d credentialData
	if len(c.Data) > 0 {
		_ = json.Unmarshal(c.Data, &d)
	}
	return sdk.CallOnly(c, leaseData{IDToken: d.IDToken, AccountID: d.AccountID, SIWC: d.SIWC})
}
