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

func museAccount(t *testing.T, p sdktest.RedirectProbe) protocol.Account {
	t.Helper()
	settings, err := json.Marshal(map[string]string{"base_url": p.URL, "mint_url": p.URL + "/mint"})
	if err != nil {
		t.Fatal(err)
	}
	return protocol.Account{ID: "meta", Settings: settings, Credential: &protocol.Credential{
		Kind: protocol.CredentialOAuth, AccessToken: p.Secret, RefreshToken: "dca:" + p.Secret,
	}}
}

func TestCredentialedRequestsDoNotFollowCrossOriginRedirects(t *testing.T) {
	t.Setenv(protocol.EnvTestLoginHosts, "1")
	t.Run("quota with a muse login", func(t *testing.T) {
		sdktest.CrossOriginRedirects(t, func(ctx context.Context, p sdktest.RedirectProbe) error {
			trustProbe(t, p)
			_, err := quota(ctx, sdk.QuotaCall{ID: "q", Account: museAccount(t, p)})
			return err
		})
	})
	t.Run("token refresh", func(t *testing.T) {
		sdktest.CrossOriginRedirects(t, func(ctx context.Context, p sdktest.RedirectProbe) error {
			trustProbe(t, p)
			_, err := refresh(ctx, sdk.RefreshCall{ID: "r", Account: museAccount(t, p)})
			return err
		})
	})
}
