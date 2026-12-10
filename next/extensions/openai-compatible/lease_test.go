package main

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

func TestLeaseAPIKey(t *testing.T) {
	stored := &protocol.Credential{
		Kind:         protocol.CredentialAPIKey,
		APIKey:       "sk-test-key",
		RefreshToken: "secret-refresh",
		RefreshAt:    12345,
		Data:         json.RawMessage(`{"base_url":"https://api.example.com/v1","extra":"drop-me"}`),
	}
	got, err := lease(context.Background(), sdk.LeaseCall{Account: protocol.Account{ID: "a", Credential: stored}})
	if err != nil {
		t.Fatal(err)
	}
	if problem := protocol.LeaseProblem(stored, got); problem != "" {
		t.Fatalf("the lease %s", problem)
	}
	if got.Kind != protocol.CredentialAPIKey || got.APIKey != "sk-test-key" {
		t.Fatalf("lease = %+v", got)
	}
	if strings.Contains(string(got.Data), "drop-me") || strings.Contains(string(got.Data), "extra") {
		t.Errorf("lease kept unknown extra data: %s", got.Data)
	}
	if base, ok := sdk.KeyAddress(got); !ok || base != "https://api.example.com/v1" {
		t.Errorf("key address = %q, %v; want https://api.example.com/v1", base, ok)
	}

	unbound := &protocol.Credential{
		Kind:   protocol.CredentialAPIKey,
		APIKey: "sk-unbound",
		Data:   json.RawMessage(`{"extra":"drop-me"}`),
	}
	got, err = lease(context.Background(), sdk.LeaseCall{Account: protocol.Account{ID: "b", Credential: unbound}})
	if err != nil {
		t.Fatal(err)
	}
	if problem := protocol.LeaseProblem(unbound, got); problem != "" {
		t.Fatalf("unbound lease %s", problem)
	}
	if len(got.Data) != 0 {
		t.Errorf("unbound lease data = %s, want empty", got.Data)
	}
}

func TestLeaseKeylessAndUnsupported(t *testing.T) {
	for name, cred := range map[string]*protocol.Credential{
		"keyless":    {Kind: credentialNone},
		"nil":        nil,
		"empty_key":  {Kind: protocol.CredentialAPIKey},
		"other_kind": {Kind: protocol.CredentialOAuth, AccessToken: "tok"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := lease(context.Background(), sdk.LeaseCall{Account: protocol.Account{ID: "a", Credential: cred}})
			var e *llm.Error
			if !errors.As(err, &e) || e.Code != llm.CodeUnsupported || e.Scope != llm.ScopeCredential {
				t.Fatalf("err = %v, want unsupported credential", err)
			}
		})
	}
}
