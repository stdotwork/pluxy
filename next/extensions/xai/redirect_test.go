package main

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
	"github.com/stdotwork/pluxy/next/sdk/sdktest"
)

func trustProbe(t *testing.T, p sdktest.RedirectProbe) {
	t.Helper()
	originals := map[**http.Client]*http.Client{&client: client, &authClient: authClient}
	for slot, original := range originals {
		trusting := *original
		trusting.Transport = sdk.Upstream(&http.Transport{TLSClientConfig: &tls.Config{RootCAs: p.RootCAs}})
		*slot = &trusting
	}
	t.Cleanup(func() {
		for slot, original := range originals {
			*slot = original
		}
	})
}

func probeSettings(t *testing.T, p sdktest.RedirectProbe) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(map[string]string{"base_url": p.URL, "auth_issuer": p.URL})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestCredentialedRequestsDoNotFollowCrossOriginRedirects(t *testing.T) {
	t.Setenv(protocol.EnvTestLoginHosts, "1")
	apiKey := func(p sdktest.RedirectProbe) *protocol.Credential {
		return &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: p.Secret}
	}
	grokLogin := func(p sdktest.RedirectProbe) *protocol.Credential {
		data, _ := json.Marshal(credentialData{TokenEndpoint: p.URL + "/token"})
		return &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: p.Secret, RefreshToken: p.Secret, Data: data}
	}
	creds := map[string]func(sdktest.RedirectProbe) *protocol.Credential{"api key": apiKey, "grok login": grokLogin}
	for kind, cred := range creds {
		t.Run("model list with "+kind, func(t *testing.T) {
			sdktest.CrossOriginRedirects(t, func(ctx context.Context, p sdktest.RedirectProbe) error {
				trustProbe(t, p)
				_, err := models(ctx, sdk.ModelsCall{ID: "m", Account: protocol.Account{ID: "xai", Settings: probeSettings(t, p), Credential: cred(p)}})
				return err
			})
		})
	}
	t.Run("check with an api key", func(t *testing.T) {
		sdktest.CrossOriginRedirects(t, func(ctx context.Context, p sdktest.RedirectProbe) error {
			trustProbe(t, p)
			_, err := check(ctx, sdk.CheckCall{ID: "k", Account: protocol.Account{ID: "xai", Settings: probeSettings(t, p), Credential: apiKey(p)}})
			return err
		})
	})
	t.Run("quota with a grok login", func(t *testing.T) {
		sdktest.CrossOriginRedirects(t, func(ctx context.Context, p sdktest.RedirectProbe) error {
			trustProbe(t, p)
			_, err := quota(ctx, sdk.QuotaCall{ID: "q", Account: protocol.Account{ID: "xai", Settings: probeSettings(t, p), Credential: grokLogin(p)}})
			return err
		})
	})
	t.Run("api key login", func(t *testing.T) {
		sdktest.CrossOriginRedirects(t, func(ctx context.Context, p sdktest.RedirectProbe) error {
			trustProbe(t, p)
			_, err := login(ctx, sdk.LoginCall{Account: protocol.Account{ID: "xai", Settings: probeSettings(t, p)}, Method: "api_key", Input: map[string]string{"api_key": p.Secret}}, nil)
			return err
		})
	})
	t.Run("token refresh", func(t *testing.T) {
		sdktest.CrossOriginRedirects(t, func(ctx context.Context, p sdktest.RedirectProbe) error {
			trustProbe(t, p)
			_, err := refresh(ctx, sdk.RefreshCall{ID: "r", Account: protocol.Account{ID: "xai", Settings: probeSettings(t, p), Credential: grokLogin(p)}})
			return err
		})
	})
}
