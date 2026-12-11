package main

import (
	"net/http"
	"slices"
	"strings"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

const oauthBeta = "oauth-2025-04-20"

const oauthTokenPrefix = "sk-ant-oat"

func authorize(req *http.Request, cred *protocol.Credential) (*http.Request, error) {
	bound, err := sdk.BoundKey(cred)
	if err != nil {
		return req, err
	}
	if err := sdk.KeyAt(req.URL, bound); err != nil {
		return req, err
	}
	gateway := !isAnthropicBase(req.URL.Scheme + "://" + req.URL.Host)
	return req.WithContext(sdk.WithKeyAddress(req.Context(), bound)), setAuth(req.Header, cred, gateway)
}

func setKey(h http.Header, key string, gateway bool) {
	h.Set("X-Api-Key", key)
	if gateway {
		h.Set("Authorization", "Bearer "+key)
	}
}

func setAuth(h http.Header, cred *protocol.Credential, gateway bool) error {
	switch {
	case cred == nil:
	case cred.Kind == protocol.CredentialAPIKey && isOAuthToken(cred.APIKey):
		bearer(h, cred.APIKey)
		return nil
	case cred.Kind == protocol.CredentialAPIKey && cred.APIKey != "":
		setKey(h, cred.APIKey, gateway)
		return nil
	case cred.Kind == protocol.CredentialOAuth && cred.AccessToken != "":
		bearer(h, cred.AccessToken)
		return nil
	}
	return &llm.Error{Code: llm.CodeAuth, Message: "the account has no usable credential; add an API key or log in again", Scope: llm.ScopeCredential}
}

func bearer(h http.Header, token string) {
	h.Set("Authorization", "Bearer "+token)
	h.Set("Anthropic-Beta", withBeta(h.Get("Anthropic-Beta"), oauthBeta))
}

func isOAuthToken(key string) bool {
	return strings.HasPrefix(key, oauthTokenPrefix)
}

func isSetupToken(c *protocol.Credential) bool {
	switch {
	case c == nil:
		return false
	case c.Kind == protocol.CredentialAPIKey:
		return isOAuthToken(c.APIKey)
	}
	return c.Kind == protocol.CredentialOAuth && c.RefreshToken == "" && isOAuthToken(c.AccessToken)
}

func withBeta(list, beta string) string {
	var out []string
	for _, b := range strings.Split(list, ",") {
		if b = strings.TrimSpace(b); b != "" {
			out = append(out, b)
		}
	}
	if !slices.Contains(out, beta) {
		out = append(out, beta)
	}
	return strings.Join(out, ",")
}
