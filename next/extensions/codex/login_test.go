package main

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/extensions/codex/codextest"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
	"github.com/stdotwork/pluxy/next/sdk/sdktest"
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

func TestRefreshSendsWhatTheOfficialClientSends(t *testing.T) {
	cases := map[string]string{
		protocol.RefreshScheduled: "scheduled",
		protocol.RefreshExpiry:    "proactive_expiry",
		protocol.RefreshRejected:  "unauthorized_recovery",
		protocol.RefreshManual:    "forced",
		"":                        "",
	}
	for reason, want := range cases {
		srv := codextest.New(t)
		access, refreshToken, _ := srv.Grant()
		if _, err := refresh(context.Background(), sdk.RefreshCall{Account: testAccount(srv, subscription(access, refreshToken)), Reason: reason}); err != nil {
			t.Fatalf("reason %q: %v", reason, err)
		}
		got := srv.Renewals()
		wantBody := map[string]string{"client_id": clientID, "grant_type": "refresh_token", "refresh_token": refreshToken}
		if want != "" {
			wantBody["refresh_reason"] = want
		}
		if len(got) != 1 || !maps.Equal(got[0], wantBody) {
			t.Errorf("reason %q: renewal bodies %v, want one %v", reason, got, wantBody)
		}
	}
}

func TestSlowRenewalEndsAsUnavailable(t *testing.T) {
	srv := codextest.New(t)
	srv.RefreshDelay = time.Minute
	defer func(d time.Duration) { refreshTimeout = d }(refreshTimeout)
	refreshTimeout = 50 * time.Millisecond
	access, refreshToken, _ := srv.Grant()
	_, err := refresh(context.Background(), sdk.RefreshCall{Account: testAccount(srv, subscription(access, refreshToken))})
	var e *llm.Error
	if !errors.As(err, &e) || e.Code != llm.CodeUnavailable || e.Scope != llm.ScopeEndpoint || e.Retryable {
		t.Errorf("err = %v, want a non-retryable unavailable error for the endpoint", err)
	}
}

func TestSignInWithoutAnAccountIsRefused(t *testing.T) {
	if _, err := grantFrom(&tokenResponse{AccessToken: "a", RefreshToken: "r"}, nil); err == nil {
		t.Error("a sign-in that names no ChatGPT account was accepted")
	}
}

func TestRenewalWithoutIDTokenOrAccountKeepsTheNewTokens(t *testing.T) {
	srv := codextest.New(t)
	srv.RefreshNoID = true
	access, refreshToken, _ := srv.Grant()
	old := &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: access, RefreshToken: refreshToken}
	got, err := refresh(context.Background(), sdk.RefreshCall{Account: testAccount(srv, old)})
	if err != nil {
		t.Fatalf("the renewal failed, losing the rotated refresh token: %v", err)
	}
	if got.AccessToken == "" || got.AccessToken == access || got.RefreshToken == "" || got.RefreshToken == refreshToken {
		t.Errorf("tokens %q, %q; want the renewed pair", got.AccessToken, got.RefreshToken)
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

func TestDeviceSignInOutlastsRateLimitedPolls(t *testing.T) {
	srv := codextest.New(t)
	srv.DeviceThrottles = 2
	set, err := readSettings(testAccount(srv, nil).Settings)
	if err != nil {
		t.Fatal(err)
	}
	session := sdktest.NewLoginSession()
	type result struct {
		g   *protocol.Grant
		err error
	}
	done := make(chan result, 1)
	go func() {
		g, err := deviceLogin(t.Context(), set, session)
		done <- result{g, err}
	}()
	srv.ApproveDevice(session.NextPrompt(t).UserCode)
	select {
	case r := <-done:
		if r.err != nil {
			t.Fatalf("device sign-in after two 429 polls: %v", r.err)
		}
		if r.g.Label != codextest.Email || r.g.Credential.AccessToken == "" {
			t.Errorf("grant = %+v, want the account's tokens", r.g)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the device sign-in did not finish within 30s")
	}
	if n := srv.Throttled(); n != 2 {
		t.Errorf("the login server answered %d polls with 429, want 2", n)
	}
}

func TestRenewalSlowerThanThirtySecondsArrives(t *testing.T) {
	if testing.Short() {
		t.Skip("waits 31s for the token endpoint")
	}
	srv := codextest.New(t)
	srv.RefreshDelay = 31 * time.Second
	access, refreshToken, _ := srv.Grant()
	got, err := refresh(t.Context(), sdk.RefreshCall{Account: testAccount(srv, subscription(access, refreshToken))})
	if err != nil {
		t.Fatalf("a renewal the token endpoint answered after 31s: %v", err)
	}
	if got.AccessToken == access || got.RefreshToken == "" || got.RefreshToken == refreshToken {
		t.Errorf("tokens = %q, %q; want the rotated pair", got.AccessToken, got.RefreshToken)
	}
}
