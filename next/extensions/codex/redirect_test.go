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
	originals := map[**http.Client]*http.Client{&client: client, &loginClient: loginClient, &authClient: authClient}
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
	raw, err := json.Marshal(map[string]string{"base_url": p.URL, "auth_base_url": p.URL})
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
	subscription := func(p sdktest.RedirectProbe) *protocol.Credential {
		return &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: p.Secret, RefreshToken: p.Secret}
	}
	creds := map[string]func(sdktest.RedirectProbe) *protocol.Credential{"api key": apiKey, "subscription": subscription}
	for kind, cred := range creds {
		t.Run("generate with "+kind, func(t *testing.T) {
			sdktest.CrossOriginRedirects(t, func(ctx context.Context, p sdktest.RedirectProbe) error {
				trustProbe(t, p)
				s, err := readSettings(probeSettings(t, p))
				if err != nil {
					return err
				}
				a, err := accountOf(cred(p))
				if err != nil {
					return err
				}
				req := responsesReq("gpt-5", `{"model":"gpt-5","input":"`+p.Secret+`"}`, nil)
				ur, err := buildRequest(req, "acct", s, a, false)
				if err != nil {
					return err
				}
				resp, err := post(ctx, req, ur, ur.body, s, a)
				if err == nil {
					resp.Body.Close()
				}
				return err
			})
		})
		t.Run("model list with "+kind, func(t *testing.T) {
			sdktest.CrossOriginRedirects(t, func(ctx context.Context, p sdktest.RedirectProbe) error {
				trustProbe(t, p)
				_, err := listModels(ctx, sdk.ModelsCall{ID: "m", Account: protocol.Account{ID: "codex", Settings: probeSettings(t, p), Credential: cred(p)}})
				return err
			})
		})
	}
	t.Run("quota with a subscription", func(t *testing.T) {
		sdktest.CrossOriginRedirects(t, func(ctx context.Context, p sdktest.RedirectProbe) error {
			trustProbe(t, p)
			_, err := quota(ctx, sdk.QuotaCall{ID: "q", Account: protocol.Account{ID: "codex", Settings: probeSettings(t, p), Credential: subscription(p)}})
			return err
		})
	})
	t.Run("api key login", func(t *testing.T) {
		sdktest.CrossOriginRedirects(t, func(ctx context.Context, p sdktest.RedirectProbe) error {
			trustProbe(t, p)
			_, err := login(ctx, sdk.LoginCall{Account: protocol.Account{ID: "codex"}, Method: "api_key", Input: map[string]string{"api_key": p.Secret, "base_url": p.URL}}, nil)
			return err
		})
	})
	t.Run("token refresh", func(t *testing.T) {
		sdktest.CrossOriginRedirects(t, func(ctx context.Context, p sdktest.RedirectProbe) error {
			trustProbe(t, p)
			_, err := refresh(ctx, sdk.RefreshCall{ID: "r", Account: protocol.Account{ID: "codex", Settings: probeSettings(t, p), Credential: subscription(p)}})
			return err
		})
	})
}
