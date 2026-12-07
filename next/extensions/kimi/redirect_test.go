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
	raw, err := json.Marshal(map[string]string{"base_url": p.URL, "auth_base_url": p.URL})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestCredentialedRequestsDoNotFollowCrossOriginRedirects(t *testing.T) {
	t.Setenv(protocol.EnvTestLoginHosts, "1")
	kimiLogin := func(p sdktest.RedirectProbe) *protocol.Credential {
		data, _ := json.Marshal(credentialData{DeviceID: "probe-device"})
		return &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: p.Secret, RefreshToken: p.Secret, Data: data}
	}
	t.Run("quota with a kimi login", func(t *testing.T) {
		sdktest.CrossOriginRedirects(t, func(ctx context.Context, p sdktest.RedirectProbe) error {
			trustProbe(t, p)
			_, err := quota(ctx, sdk.QuotaCall{ID: "q", Account: protocol.Account{ID: "kimi", Settings: probeSettings(t, p), Credential: kimiLogin(p)}})
			return err
		})
	})
	t.Run("api key login", func(t *testing.T) {
		sdktest.CrossOriginRedirects(t, func(ctx context.Context, p sdktest.RedirectProbe) error {
			trustProbe(t, p)
			_, err := login(ctx, sdk.LoginCall{Account: protocol.Account{ID: "kimi", Settings: probeSettings(t, p)}, Method: "api_key", Input: map[string]string{"api_key": p.Secret}}, nil)
			return err
		})
	})
	t.Run("token refresh", func(t *testing.T) {
		sdktest.CrossOriginRedirects(t, func(ctx context.Context, p sdktest.RedirectProbe) error {
			trustProbe(t, p)
			_, err := refresh(ctx, sdk.RefreshCall{ID: "r", Account: protocol.Account{ID: "kimi", Settings: probeSettings(t, p), Credential: kimiLogin(p)}})
			return err
		})
	})
}
