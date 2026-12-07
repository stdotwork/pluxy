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

func probeSettings(t *testing.T, p sdktest.RedirectProbe) settings {
	t.Helper()
	raw, err := json.Marshal(map[string]string{"base_url": p.URL, "auth_base_url": p.URL})
	if err != nil {
		t.Fatal(err)
	}
	s, err := readSettings(context.Background(), raw)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestCredentialedRequestsDoNotFollowCrossOriginRedirects(t *testing.T) {
	t.Setenv(protocol.EnvTestLoginHosts, "1")
	googleLogin := func(p sdktest.RedirectProbe) *protocol.Credential {
		data, _ := json.Marshal(credentialData{ProjectID: "probe-project"})
		return &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: p.Secret, RefreshToken: p.Secret, Data: data}
	}
	t.Run("generate", func(t *testing.T) {
		sdktest.CrossOriginRedirects(t, func(ctx context.Context, p sdktest.RedirectProbe) error {
			trustProbe(t, p)
			cred := googleLogin(p)
			call := sdk.Call{ID: "c", Request: llm.Request{Model: "gemini-2.5-pro"}}
			built := builtBody{inner: map[string]json.RawMessage{"contents": json.RawMessage(`[{"role":"user","parts":[{"text":"hi"}]}]`)}}
			resp, err := sendGenerate(ctx, call, probeSettings(t, p), cred, readData(cred), built)
			if err == nil {
				resp.Body.Close()
			}
			return err
		})
	})
	t.Run("model list", func(t *testing.T) {
		sdktest.CrossOriginRedirects(t, func(ctx context.Context, p sdktest.RedirectProbe) error {
			trustProbe(t, p)
			fetchModels(ctx, probeSettings(t, p), p.Secret, "probe-project")
			return nil
		})
	})
	t.Run("project lookup", func(t *testing.T) {
		sdktest.CrossOriginRedirects(t, func(ctx context.Context, p sdktest.RedirectProbe) error {
			trustProbe(t, p)
			_, err := findProject(ctx, probeSettings(t, p), p.Secret)
			return err
		})
	})
	t.Run("user info", func(t *testing.T) {
		sdktest.CrossOriginRedirects(t, func(ctx context.Context, p sdktest.RedirectProbe) error {
			trustProbe(t, p)
			set := probeSettings(t, p)
			_, err := fetchEmail(ctx, set.endpoints().userinfo, p.Secret, set.UserAgent)
			return err
		})
	})
	t.Run("token refresh", func(t *testing.T) {
		sdktest.CrossOriginRedirects(t, func(ctx context.Context, p sdktest.RedirectProbe) error {
			trustProbe(t, p)
			raw, err := json.Marshal(map[string]string{"base_url": p.URL, "auth_base_url": p.URL})
			if err != nil {
				return err
			}
			_, err = refresh(ctx, sdk.RefreshCall{ID: "r", Account: protocol.Account{ID: "antigravity", Settings: raw, Credential: googleLogin(p)}})
			return err
		})
	})
}
