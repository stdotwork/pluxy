package main

import (
	"net/http"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

func TestIsOAuthTokenMatchesPrefixOnly(t *testing.T) {
	cases := []struct {
		key  string
		want bool
	}{
		{"sk-ant-oat01-fake-token", true},
		{"sk-ant-oat", true},
		{"gw-sk-ant-oat01-x", false},
		{"sk-ant-api03-sk-ant-oat", false},
		{" sk-ant-oat01-fake", false},
		{"sk-ant-api03-fake", false},
		{"", false},
	}
	for _, tc := range cases {
		if got := isOAuthToken(tc.key); got != tc.want {
			t.Errorf("isOAuthToken(%q) = %v, want %v", tc.key, got, tc.want)
		}
	}
}

func TestIsSetupToken(t *testing.T) {
	cases := []struct {
		name string
		cred *protocol.Credential
		want bool
	}{
		{"nil credential", nil, false},
		{"api key with oauth prefix", &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "sk-ant-oat01-fake"}, true},
		{"api key containing oauth substring", &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "gw-sk-ant-oat01-x"}, false},
		{"regular api key", &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "sk-ant-api03-fake"}, false},
		{"oauth without refresh token and oauth prefix", &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: "sk-ant-oat01-fake"}, true},
		{"oauth with refresh token", &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: "sk-ant-oat01-fake", RefreshToken: "sk-ant-ort01-fake"}, false},
		{"oauth without refresh token and non-prefix substring", &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: "gw-sk-ant-oat01-x"}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isSetupToken(tc.cred); got != tc.want {
				t.Errorf("isSetupToken(%+v) = %v, want %v", tc.cred, got, tc.want)
			}
		})
	}
}

func TestSetAuthHeaders(t *testing.T) {
	for _, key := range []string{"gw-sk-ant-oat01-x", "sk-ant-api03-sk-ant-oat", "sk-ant-api03-plain-fake"} {
		h := http.Header{}
		if err := setAuth(h, &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: key}, false); err != nil {
			t.Fatalf("setAuth(%q): %v", key, err)
		}
		if got := h.Get("X-Api-Key"); got != key {
			t.Errorf("key %q: X-Api-Key = %q, want %q", key, got, key)
		}
		if got := h.Get("Authorization"); got != "" {
			t.Errorf("key %q: Authorization = %q, want empty", key, got)
		}
		if got := h.Get("Anthropic-Beta"); got != "" {
			t.Errorf("key %q: Anthropic-Beta = %q, want empty", key, got)
		}
	}

	t.Run("api key with oauth prefix uses bearer and oauth beta", func(t *testing.T) {
		h := http.Header{}
		const token = "sk-ant-oat01-fake-token"
		if err := setAuth(h, &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: token}, false); err != nil {
			t.Fatal(err)
		}
		if got := h.Get("Authorization"); got != "Bearer "+token {
			t.Errorf("Authorization = %q, want %q", got, "Bearer "+token)
		}
		if got := h.Get("X-Api-Key"); got != "" {
			t.Errorf("X-Api-Key = %q, want empty", got)
		}
		if got := h.Get("Anthropic-Beta"); got != oauthBeta {
			t.Errorf("Anthropic-Beta = %q, want %q", got, oauthBeta)
		}
	})

	t.Run("oauth access token uses bearer and oauth beta", func(t *testing.T) {
		h := http.Header{}
		const token = "fake-access-token"
		if err := setAuth(h, &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: token}, false); err != nil {
			t.Fatal(err)
		}
		if got := h.Get("Authorization"); got != "Bearer "+token {
			t.Errorf("Authorization = %q, want %q", got, "Bearer "+token)
		}
		if got := h.Get("X-Api-Key"); got != "" {
			t.Errorf("X-Api-Key = %q, want empty", got)
		}
		if got := h.Get("Anthropic-Beta"); got != oauthBeta {
			t.Errorf("Anthropic-Beta = %q, want %q", got, oauthBeta)
		}
	})

	for _, tc := range []struct {
		name string
		cred *protocol.Credential
	}{
		{"nil credential", nil},
		{"empty api key", &protocol.Credential{Kind: protocol.CredentialAPIKey}},
		{"empty oauth token", &protocol.Credential{Kind: protocol.CredentialOAuth}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := setAuth(http.Header{}, tc.cred, false)
			e := llmError(t, err)
			if e.Code != llm.CodeAuth || e.Scope != llm.ScopeCredential {
				t.Errorf("error = %+v, want auth on credential", e)
			}
		})
	}
}
