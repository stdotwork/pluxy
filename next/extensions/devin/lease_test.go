package main

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

func TestLeaseAPIKey(t *testing.T) {
	stored := &protocol.Credential{
		Kind:         protocol.CredentialAPIKey,
		APIKey:       "devin-session-token$abc",
		RefreshToken: "secret-refresh",
		RefreshAt:    12345,
		Data:         json.RawMessage(`{"base_url":"https://server.codeium.com","extra":"drop-me"}`),
	}
	got, err := lease(context.Background(), sdk.LeaseCall{Account: protocol.Account{ID: "d", Credential: stored}})
	if err != nil {
		t.Fatal(err)
	}
	if problem := protocol.LeaseProblem(stored, got); problem != "" {
		t.Fatalf("the lease %s", problem)
	}
	if got.Kind != protocol.CredentialAPIKey || got.APIKey != stored.APIKey {
		t.Fatalf("lease = %+v", got)
	}
	if strings.Contains(string(got.Data), "drop-me") || strings.Contains(string(got.Data), "extra") {
		t.Errorf("lease kept unknown extra data: %s", got.Data)
	}
	if base, ok := sdk.KeyAddress(got); !ok || base != "https://server.codeium.com" {
		t.Errorf("key address = %q, %v; want https://server.codeium.com", base, ok)
	}
}

func TestLeaseOAuth(t *testing.T) {
	exp := time.Now().Add(time.Hour).Unix()
	stored := &protocol.Credential{
		Kind:         protocol.CredentialOAuth,
		AccessToken:  "devin-session-token$oauth",
		RefreshToken: "secret-refresh",
		RefreshAt:    exp - 600,
		ExpiresAt:    exp,
		Data:         json.RawMessage(`{"extra":"drop-me"}`),
	}
	got, err := lease(context.Background(), sdk.LeaseCall{Account: protocol.Account{ID: "d", Credential: stored}})
	if err != nil {
		t.Fatal(err)
	}
	if problem := protocol.LeaseProblem(stored, got); problem != "" {
		t.Fatalf("the lease %s", problem)
	}
	if got.Kind != protocol.CredentialOAuth || got.AccessToken != stored.AccessToken || got.ExpiresAt != exp {
		t.Fatalf("lease = %+v", got)
	}
	if len(got.Data) != 0 {
		t.Errorf("oauth lease data = %s, want empty", got.Data)
	}
}

func TestLeaseUnsupported(t *testing.T) {
	for name, cred := range map[string]*protocol.Credential{
		"nil":           nil,
		"empty_api_key": {Kind: protocol.CredentialAPIKey},
		"empty_oauth":   {Kind: protocol.CredentialOAuth, RefreshToken: "only-refresh"},
		"unknown_kind":  {Kind: "other", APIKey: "k"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := lease(context.Background(), sdk.LeaseCall{Account: protocol.Account{ID: "d", Credential: cred}})
			var e *llm.Error
			if !errors.As(err, &e) || e.Code != llm.CodeUnsupported || e.Scope != llm.ScopeCredential {
				t.Fatalf("err = %v, want unsupported credential", err)
			}
		})
	}
}
