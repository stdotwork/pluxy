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

func probeAccount(t *testing.T, p sdktest.RedirectProbe, wire string) protocol.Account {
	t.Helper()
	settings, err := json.Marshal(map[string]string{"base_url": p.URL, "wire_api": wire, "quota": quotaDeepSeek})
	if err != nil {
		t.Fatal(err)
	}
	return protocol.Account{ID: "compatible", Settings: settings, Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: p.Secret}}
}

func TestCredentialedRequestsDoNotFollowCrossOriginRedirects(t *testing.T) {
	for _, wire := range []string{wireChat, wireResponses, wireMessages, wireGemini} {
		t.Run("generate on the "+wire+" wire", func(t *testing.T) {
			sdktest.CrossOriginRedirects(t, func(ctx context.Context, p sdktest.RedirectProbe) error {
				trustProbe(t, p)
				call := sdk.Call{ID: "c", Account: probeAccount(t, p, wire)}
				s, info, key, err := account(call)
				if err != nil {
					return err
				}
				resp, err := postBody(ctx, call, s, info, key, "/probe", []byte(`{"input":"`+p.Secret+`"}`))
				if err == nil {
					resp.Body.Close()
				}
				return err
			})
		})
		t.Run("model list on the "+wire+" wire", func(t *testing.T) {
			sdktest.CrossOriginRedirects(t, func(ctx context.Context, p sdktest.RedirectProbe) error {
				trustProbe(t, p)
				_, err := listModels(ctx, sdk.ModelsCall{ID: "m", Account: probeAccount(t, p, wire)})
				return err
			})
		})
		t.Run("check on the "+wire+" wire", func(t *testing.T) {
			sdktest.CrossOriginRedirects(t, func(ctx context.Context, p sdktest.RedirectProbe) error {
				trustProbe(t, p)
				_, err := check(ctx, sdk.CheckCall{ID: "k", Account: probeAccount(t, p, wire)})
				return err
			})
		})
		t.Run("api key login on the "+wire+" wire", func(t *testing.T) {
			sdktest.CrossOriginRedirects(t, func(ctx context.Context, p sdktest.RedirectProbe) error {
				trustProbe(t, p)
				raw, err := json.Marshal(map[string]string{"base_url": p.URL, "wire_api": wire})
				if err != nil {
					return err
				}
				_, err = login(ctx, sdk.LoginCall{Method: "api_key", Account: protocol.Account{Settings: raw}, Input: map[string]string{"api_key": p.Secret}}, nil)
				return err
			})
		})
	}
	t.Run("quota", func(t *testing.T) {
		sdktest.CrossOriginRedirects(t, func(ctx context.Context, p sdktest.RedirectProbe) error {
			trustProbe(t, p)
			_, err := quota(ctx, sdk.QuotaCall{ID: "q", Account: probeAccount(t, p, wireChat)})
			return err
		})
	})
}
