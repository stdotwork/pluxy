package main

import (
	"context"
	"encoding/json"

	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

type leaseData struct {
	PlanType  *string `json:"plan_type,omitempty"`
	AccountID string  `json:"account_id,omitempty"`
	SIWC      bool    `json:"siwc,omitempty"`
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
	ld := leaseData{AccountID: d.accountID(), SIWC: d.SIWC}
	if plan, signedIn := d.plan(); signedIn {
		ld.PlanType = &plan
	}
	return sdk.CallOnly(c, ld)
}
