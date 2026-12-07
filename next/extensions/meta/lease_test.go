package main

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

func leaseOf(c *protocol.Credential) (*protocol.Credential, error) {
	return lease(context.Background(), sdk.LeaseCall{Account: protocol.Account{ID: "m", Credential: c}})
}

func TestLeaseKeepsKeyAndBaseURLOnly(t *testing.T) {
	data, _ := json.Marshal(map[string]string{"base_url": "https://relay.example/v1", "user_email": "me@example.com", "dca": "dca:secret"})
	got, err := leaseOf(&protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: "key-1", RefreshToken: "dca:secret", RefreshAt: 5, ExpiresAt: 99, APIKey: "stray", Data: data})
	if err != nil {
		t.Fatal(err)
	}
	want := &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: "key-1", ExpiresAt: 99, Data: json.RawMessage(`{"base_url":"https://relay.example/v1"}`)}
	gotJSON, _ := json.Marshal(got)
	wantJSON, _ := json.Marshal(want)
	if string(gotJSON) != string(wantJSON) {
		t.Errorf("lease = %s, want %s", gotJSON, wantJSON)
	}
}

func TestLeaseOfAPIKey(t *testing.T) {
	got, err := leaseOf(&protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "key-1"})
	if err != nil || got.Kind != protocol.CredentialAPIKey || got.APIKey != "key-1" {
		t.Errorf("lease = %+v, %v", got, err)
	}
}

func TestLeaseRefusesWhatCannotCall(t *testing.T) {
	for name, c := range map[string]*protocol.Credential{
		"none":               nil,
		"no key yet":         {Kind: protocol.CredentialOAuth, RefreshToken: "dca:secret"},
		"login token":        {Kind: protocol.CredentialOAuth, AccessToken: "dca:secret", RefreshToken: "dca:secret"},
		"login token as key": {Kind: protocol.CredentialAPIKey, APIKey: "dca:secret"},
		"other kind":         {Kind: "service_account", AccessToken: "x"},
	} {
		_, err := leaseOf(c)
		var e *llm.Error
		if !errors.As(err, &e) || e.Code != llm.CodeUnsupported || e.Scope != llm.ScopeCredential {
			t.Errorf("%s: err = %v, want unsupported with scope credential", name, err)
		}
	}
}
