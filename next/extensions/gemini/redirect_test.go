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
	originalClient, originalToken := client, authClient
	trusting := func() http.RoundTripper {
		return sdk.Upstream(&http.Transport{TLSClientConfig: &tls.Config{RootCAs: p.RootCAs}})
	}
	client = &http.Client{Transport: trusting(), CheckRedirect: originalClient.CheckRedirect}
	authClient = &http.Client{Transport: trusting(), CheckRedirect: originalToken.CheckRedirect}
	t.Cleanup(func() { client, authClient = originalClient, originalToken })
}

func probeAccount(t *testing.T, p sdktest.RedirectProbe) protocol.Account {
	t.Helper()
	settings, err := json.Marshal(map[string]string{"base_url": p.URL})
	if err != nil {
		t.Fatal(err)
	}
	return protocol.Account{ID: "gemini", Settings: settings, Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: p.Secret}}
}

func TestCredentialedRequestsDoNotFollowCrossOriginRedirects(t *testing.T) {
	t.Run("generate", func(t *testing.T) {
		sdktest.CrossOriginRedirects(t, func(ctx context.Context, p sdktest.RedirectProbe) error {
			trustProbe(t, p)
			account := probeAccount(t, p)
			s, err := readSettings(account.Settings)
			if err != nil {
				return err
			}
			target, err := resolve(ctx, s, account.Credential, "gemini-2.5-pro", false)
			if err != nil {
				return err
			}
			resp, err := postBody(ctx, target, []byte(`{"contents":[{"role":"user","parts":[{"text":"`+p.Secret+`"}]}]}`), false, "gemini-2.5-pro")
			if err == nil {
				resp.Body.Close()
			}
			return err
		})
	})
	t.Run("model list", func(t *testing.T) {
		sdktest.CrossOriginRedirects(t, func(ctx context.Context, p sdktest.RedirectProbe) error {
			trustProbe(t, p)
			_, err := listModels(ctx, sdk.ModelsCall{ID: "m", Account: probeAccount(t, p)})
			return err
		})
	})
	t.Run("check", func(t *testing.T) {
		sdktest.CrossOriginRedirects(t, func(ctx context.Context, p sdktest.RedirectProbe) error {
			trustProbe(t, p)
			_, err := check(ctx, sdk.CheckCall{ID: "k", Account: probeAccount(t, p)})
			return err
		})
	})
	t.Run("api key login", func(t *testing.T) {
		sdktest.CrossOriginRedirects(t, func(ctx context.Context, p sdktest.RedirectProbe) error {
			trustProbe(t, p)
			_, err := apiKeyLogin(ctx, sdk.LoginCall{Input: map[string]string{"api_key": p.Secret}}, settings{BaseURL: p.URL})
			return err
		})
	})
}
