package main

import (
	"context"
	"crypto/tls"
	"net/http"
	"net/url"
	"testing"

	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
	"github.com/stdotwork/pluxy/next/sdk/sdktest"
)

func trusting(send func(context.Context, sdktest.RedirectProbe) error) func(context.Context, sdktest.RedirectProbe) error {
	return func(ctx context.Context, p sdktest.RedirectProbe) error {
		trust := sdk.TuneTransport(func(t *http.Transport) { t.TLSClientConfig = &tls.Config{RootCAs: p.RootCAs} })
		defer func(u, tc *http.Client) { upstream, tokenClient = u, tc }(upstream, tokenClient)
		upstream, tokenClient = sdk.NewClient(trust), sdk.NewClient(sdk.NoRedirects(), trust)
		return send(ctx, p)
	}
}

func TestCredentialStaysOnTheOriginAcrossRedirects(t *testing.T) {
	signedIn := func(secret string) *protocol.Credential {
		return &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: secret, RefreshToken: secret}
	}
	for name, send := range map[string]func(context.Context, sdktest.RedirectProbe) error{
		"chat": func(ctx context.Context, p sdktest.RedirectProbe) error {
			_, err := chat(ctx, p.URL, p.Secret, "model", false, false)
			return err
		},
		"check": func(ctx context.Context, p sdktest.RedirectProbe) error {
			_, err := check(ctx, sdk.CheckCall{Account: account(p.URL, signedIn(p.Secret))})
			return err
		},
		"quota": func(ctx context.Context, p sdktest.RedirectProbe) error {
			_, err := quota(ctx, sdk.QuotaCall{Account: account(p.URL, signedIn(p.Secret))})
			return err
		},
		"refresh": func(ctx context.Context, p sdktest.RedirectProbe) error {
			_, err := refresh(ctx, sdk.RefreshCall{Account: account(p.URL, signedIn(p.Secret))})
			return err
		},
		"api key login": func(ctx context.Context, p sdktest.RedirectProbe) error {
			_, err := apiKeyLogin(ctx, p.URL, map[string]string{"api_key": p.Secret})
			return err
		},
		"token request": func(ctx context.Context, p sdktest.RedirectProbe) error {
			f := oauthPost(ctx, p.URL+"/oauth/token", url.Values{"code": {p.Secret}, "code_verifier": {p.Secret}}, new(tokenResponse))
			return requestError(ctx, f)
		},
	} {
		t.Run(name, func(t *testing.T) { sdktest.CrossOriginRedirects(t, trusting(send)) })
	}
}
