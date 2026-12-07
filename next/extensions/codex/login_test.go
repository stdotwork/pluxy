package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/extensions/codex/codextest"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

func TestRefreshRotatesAndSchedulesRenewal(t *testing.T) {
	srv := codextest.New(t)
	srv.AccessTTL = func(int) time.Duration { return 10 * 24 * time.Hour }
	access, refreshToken, _ := srv.Grant()
	old := subscription(access, refreshToken)
	got, err := refresh(context.Background(), sdk.RefreshCall{Account: testAccount(srv, old)})
	if err != nil {
		t.Fatal(err)
	}
	if got.Kind != protocol.CredentialOAuth || got.AccessToken == "" || got.AccessToken == access {
		t.Errorf("access token not renewed: %+v", got)
	}
	if got.RefreshToken == "" || got.RefreshToken == refreshToken {
		t.Errorf("refresh token %q, want the rotated one", got.RefreshToken)
	}
	if want := got.ExpiresAt - 4*24*60*60; got.ExpiresAt == 0 || got.RefreshAt != want {
		t.Errorf("refresh_at = %d, want %d (expires_at %d minus four days)", got.RefreshAt, want, got.ExpiresAt)
	}
	var d credentialData
	_ = json.Unmarshal(got.Data, &d)
	if d.AccountID != codextest.AccountID || d.IDToken == "" {
		t.Errorf("data = %s, want account %s and an ID token", got.Data, codextest.AccountID)
	}
	if _, err := refresh(context.Background(), sdk.RefreshCall{Account: testAccount(srv, old)}); err == nil {
		t.Error("a used refresh token was accepted again")
	}
}

func TestRenewalKeepsTokensTheServerDidNotSend(t *testing.T) {
	old := subscription("old-access", "old-refresh")
	g, err := grantFrom(&tokenResponse{AccessToken: "new-access", ExpiresIn: 3600}, old)
	if err != nil {
		t.Fatal(err)
	}
	c := g.Credential
	if c.AccessToken != "new-access" || c.RefreshToken != "old-refresh" {
		t.Errorf("tokens = %q, %q; want new-access, old-refresh", c.AccessToken, c.RefreshToken)
	}
	var d credentialData
	_ = json.Unmarshal(c.Data, &d)
	if d.IDToken != codextest.IDToken() || d.AccountID != codextest.AccountID {
		t.Errorf("data = %s, want the old ID token and account", c.Data)
	}
	if c.RefreshAt != 0 {
		t.Errorf("refresh_at = %d for an hour-long token, want 0", c.RefreshAt)
	}
}

func TestTokenEndpointRedirectIsNotFollowed(t *testing.T) {
	t.Setenv(protocol.EnvTestLoginHosts, "1")
	var reached atomic.Int32
	elsewhere := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { reached.Add(1) }))
	defer elsewhere.Close()
	login := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, elsewhere.URL+"/oauth/token", http.StatusTemporaryRedirect)
	}))
	defer login.Close()
	settings, _ := json.Marshal(map[string]any{"auth_base_url": login.URL})
	acct := protocol.Account{ID: "codex", Settings: settings, Credential: subscription("access", "secret-refresh")}
	if _, err := refresh(context.Background(), sdk.RefreshCall{Account: acct}); err == nil {
		t.Error("a redirected refresh succeeded")
	}
	if n := reached.Load(); n != 0 {
		t.Errorf("the redirect target got %d requests carrying the refresh token", n)
	}
}
