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
	original := client
	client = &http.Client{
		Transport:     sdk.Upstream(&http.Transport{TLSClientConfig: &tls.Config{RootCAs: p.RootCAs}}),
		CheckRedirect: original.CheckRedirect,
	}
	t.Cleanup(func() { client = original })
}

func probeAccount(t *testing.T, p sdktest.RedirectProbe, cred *protocol.Credential) protocol.Account {
	t.Helper()
	settings, err := json.Marshal(map[string]string{"base_url": p.URL, "token_url": p.URL + "/token"})
	if err != nil {
		t.Fatal(err)
	}
	return protocol.Account{ID: "claude", Settings: settings, Credential: cred}
}

func TestCredentialedRequestsDoNotFollowCrossOriginRedirects(t *testing.T) {
	t.Setenv(protocol.EnvTestLoginHosts, "1")
	apiKey := func(p sdktest.RedirectProbe) *protocol.Credential {
		return &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: p.Secret}
	}
	oauth := func(p sdktest.RedirectProbe) *protocol.Credential {
		return &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: p.Secret, RefreshToken: p.Secret}
	}
	creds := map[string]func(sdktest.RedirectProbe) *protocol.Credential{"api key": apiKey, "oauth": oauth}
	for kind, cred := range creds {
		t.Run("generate with "+kind, func(t *testing.T) {
			sdktest.CrossOriginRedirects(t, func(ctx context.Context, p sdktest.RedirectProbe) error {
				trustProbe(t, p)
				account := probeAccount(t, p, cred(p))
				s, err := readSettings(account.Settings)
				if err != nil {
					return err
				}
				resp, err := post(ctx, sdk.Call{ID: "c", Account: account}, s, "/v1/messages", []byte(`{"model":"claude-sonnet-4-6","max_tokens":1,"messages":[{"role":"user","content":"`+p.Secret+`"}]}`), false, false, &sdk.Stream{})
				if err == nil {
					resp.Body.Close()
				}
				return err
			})
		})
		t.Run("count tokens with "+kind, func(t *testing.T) {
			sdktest.CrossOriginRedirects(t, func(ctx context.Context, p sdktest.RedirectProbe) error {
				trustProbe(t, p)
				account := probeAccount(t, p, cred(p))
				s, err := readSettings(account.Settings)
				if err != nil {
					return err
				}
				resp, err := post(ctx, sdk.Call{ID: "c", Account: account}, s, "/v1/messages/count_tokens", []byte(`{"model":"claude-sonnet-4-6","messages":[{"role":"user","content":"`+p.Secret+`"}]}`), false, false, &sdk.Stream{})
				if err == nil {
					resp.Body.Close()
				}
				return err
			})
		})
		t.Run("model list with "+kind, func(t *testing.T) {
			sdktest.CrossOriginRedirects(t, func(ctx context.Context, p sdktest.RedirectProbe) error {
				trustProbe(t, p)
				_, err := listModels(ctx, sdk.ModelsCall{ID: "m", Account: probeAccount(t, p, cred(p))})
				return err
			})
		})
	}
	t.Run("check with an api key", func(t *testing.T) {
		sdktest.CrossOriginRedirects(t, func(ctx context.Context, p sdktest.RedirectProbe) error {
			trustProbe(t, p)
			_, err := check(ctx, sdk.CheckCall{ID: "k", Account: probeAccount(t, p, apiKey(p))})
			return err
		})
	})
	t.Run("quota with oauth", func(t *testing.T) {
		sdktest.CrossOriginRedirects(t, func(ctx context.Context, p sdktest.RedirectProbe) error {
			trustProbe(t, p)
			_, err := quota(ctx, sdk.QuotaCall{ID: "q", Account: probeAccount(t, p, oauth(p))})
			return err
		})
	})
	t.Run("api key login", func(t *testing.T) {
		sdktest.CrossOriginRedirects(t, func(ctx context.Context, p sdktest.RedirectProbe) error {
			trustProbe(t, p)
			_, err := apiKeyLogin(ctx, settings{BaseURL: p.URL}, p.Secret)
			return err
		})
	})
	t.Run("token refresh", func(t *testing.T) {
		sdktest.CrossOriginRedirects(t, func(ctx context.Context, p sdktest.RedirectProbe) error {
			trustProbe(t, p)
			_, err := refresh(ctx, sdk.RefreshCall{ID: "r", Account: probeAccount(t, p, oauth(p))})
			return err
		})
	})
}
