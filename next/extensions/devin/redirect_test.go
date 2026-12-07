package main

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
	"github.com/stdotwork/pluxy/next/sdk/sdktest"
)

type discardEvents struct{}

func (discardEvents) Send(llm.Event) error { return nil }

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

func probeAccount(t *testing.T, p sdktest.RedirectProbe) protocol.Account {
	t.Helper()
	settings, err := json.Marshal(map[string]string{"base_url": p.URL, "api_base_url": p.URL})
	if err != nil {
		t.Fatal(err)
	}
	return protocol.Account{ID: "devin", Settings: settings, Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: p.Secret}}
}

func TestCredentialedRequestsDoNotFollowCrossOriginRedirects(t *testing.T) {
	t.Setenv(protocol.EnvTestLoginHosts, "1")
	t.Run("generate", func(t *testing.T) {
		sdktest.CrossOriginRedirects(t, func(ctx context.Context, p sdktest.RedirectProbe) error {
			trustProbe(t, p)
			req := llm.Request{Model: "swe-2", Items: []llm.Item{{Type: llm.ItemTypeMessage, Role: llm.RoleUser, Content: []llm.Part{{Type: llm.PartText, Text: "Hi"}}}}}
			return chat(ctx, sdk.Call{ID: "c", Account: probeAccount(t, p), Request: req}, discardEvents{})
		})
	})
	t.Run("quota", func(t *testing.T) {
		sdktest.CrossOriginRedirects(t, func(ctx context.Context, p sdktest.RedirectProbe) error {
			trustProbe(t, p)
			_, err := quota(ctx, sdk.QuotaCall{ID: "q", Account: probeAccount(t, p)})
			return err
		})
	})
	t.Run("session token login", func(t *testing.T) {
		sdktest.CrossOriginRedirects(t, func(ctx context.Context, p sdktest.RedirectProbe) error {
			trustProbe(t, p)
			account := probeAccount(t, p)
			_, err := login(ctx, sdk.LoginCall{Account: account, Method: "token", Input: map[string]string{"session_token": p.Secret}}, nil)
			return err
		})
	})
	t.Run("sign-in code exchange", func(t *testing.T) {
		sdktest.CrossOriginRedirects(t, func(ctx context.Context, p sdktest.RedirectProbe) error {
			trustProbe(t, p)
			set, err := readSettings(probeAccount(t, p).Settings)
			if err != nil {
				return err
			}
			_, err = exchange(ctx, set, p.Secret, p.Secret)
			return err
		})
	})
}
