package protocol

import (
	"encoding/json"
	"testing"
)

func TestLeaseProblem(t *testing.T) {
	stored := &Credential{Kind: CredentialOAuth, AccessToken: "at-1", RefreshToken: "rt-secret/1", ExpiresAt: 100, RefreshAt: 50,
		Data: json.RawMessage(`{"account_id":"acc"}`)}
	cases := []struct {
		name  string
		lease *Credential
		bad   bool
	}{
		{"access token and data", &Credential{Kind: CredentialOAuth, AccessToken: "at-1", ExpiresAt: 100, Data: json.RawMessage(`{"account_id":"acc"}`)}, false},
		{"minted token", &Credential{Kind: CredentialOAuth, AccessToken: "minted"}, false},
		{"none", nil, true},
		{"no kind", &Credential{AccessToken: "at-1"}, true},
		{"other kind", &Credential{Kind: CredentialAPIKey, APIKey: "k"}, true},
		{"nothing to call with", &Credential{Kind: CredentialOAuth, ExpiresAt: 100}, true},
		{"refresh token", &Credential{Kind: CredentialOAuth, AccessToken: "at-1", RefreshToken: "other"}, true},
		{"refresh_at", &Credential{Kind: CredentialOAuth, AccessToken: "at-1", RefreshAt: 50}, true},
		{"refresh token in data", &Credential{Kind: CredentialOAuth, AccessToken: "at-1", Data: json.RawMessage(`{"rt":"rt-secret/1"}`)}, true},
		{"refresh token escaped in data", &Credential{Kind: CredentialOAuth, AccessToken: "at-1", Data: json.RawMessage(`{"rt":"rt-secret\/1"}`)}, true},
	}
	for _, c := range cases {
		if got := LeaseProblem(stored, c.lease); (got != "") != c.bad {
			t.Errorf("%s: LeaseProblem = %q, want a problem: %v", c.name, got, c.bad)
		}
	}
	if got := LeaseProblem(&Credential{Kind: "service_account", Data: json.RawMessage(`{"private_key":"k"}`)},
		&Credential{Kind: "service_account", AccessToken: "minted", ExpiresAt: 100}); got != "" {
		t.Errorf("a minted token for a credential without one: %q", got)
	}
}
