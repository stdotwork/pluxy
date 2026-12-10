package e2e

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/examples/oauth/oauthtest"
)

type signInAccount struct {
	ID, State   string
	ServesUntil *time.Time `json:"serves_until"`
	Health      struct {
		State, Why string
		Failures   *struct{ Count int }
	}
}

func signedInAccount(t *testing.T, base string) signInAccount {
	t.Helper()
	var l struct {
		Accounts []signInAccount `json:"accounts"`
	}
	if code := manage(t, base, "GET", "/accounts", nil, &l); code != http.StatusOK || len(l.Accounts) != 1 {
		t.Fatalf("GET /accounts: status %d, %+v", code, l)
	}
	return l.Accounts[0]
}

func chatAnswer(t *testing.T, base string) (int, string) {
	t.Helper()
	resp := post(t, context.Background(), base, clientKey, plainBody)
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	return resp.StatusCode, string(raw)
}

func refusedSignInCore(t *testing.T, ttl time.Duration) (*oauthtest.Server, string) {
	t.Helper()
	srv := oauthtest.New(t)
	srv.AccessTTL = func(int) time.Duration { return ttl }
	srv.RefreshFailure = "invalid_grant"
	base, _ := startOAuthCore(t)
	deviceLogin(t, base, srv, "work")
	return srv, base
}

func waitForRefusedRenewal(t *testing.T, base string) {
	t.Helper()
	if code, body := chatAnswer(t, base); code != http.StatusOK {
		t.Fatalf("the first request: status %d: %s", code, body)
	}
	deadline := time.Now().Add(5 * time.Second)
	for a := signedInAccount(t, base); a.State != "reauth_required"; a = signedInAccount(t, base) {
		if time.Now().After(deadline) {
			t.Fatalf("state %q after the refused renewal, want reauth_required", a.State)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func heldForSignIn(t *testing.T, base, when string) {
	t.Helper()
	if code, body := chatAnswer(t, base); code == http.StatusOK || !strings.Contains(body, "needs a new sign-in") {
		t.Errorf("a request %s: status %d: %s; want it refused as needing a new sign-in", when, code, body)
	}
}

func TestRefusedRenewalServesTheSignInUntilItExpires(t *testing.T) {
	t.Parallel()
	const ttl = 20 * time.Second
	srv, base := refusedSignInCore(t, ttl)
	expires := time.Now().Add(ttl)
	waitForRefusedRenewal(t, base)
	if left := time.Until(expires); left < 5*time.Second {
		t.Fatalf("the sign-in and the refused renewal took until %s before the token expires; too slow to check that it still serves", left)
	}
	if code, body := chatAnswer(t, base); code != http.StatusOK {
		t.Errorf("a request after the refused renewal, with the token still valid: status %d: %s", code, body)
	}
	if a := signedInAccount(t, base); a.Health.State != "needs_login" || !strings.Contains(a.Health.Why, "still works until") || a.ServesUntil == nil {
		t.Errorf("account %+v while the token lasts, want needs_login saying until when it works, and serves_until", a)
	}

	time.Sleep(time.Until(expires) + 1500*time.Millisecond)
	heldForSignIn(t, base, "after the token expired")
	if a := signedInAccount(t, base); a.Health.State != "needs_login" || strings.Contains(a.Health.Why, "still works") || a.ServesUntil != nil {
		t.Errorf("account %+v after the expiry, want needs_login without a time it serves until", a)
	}
	if c := srv.RefreshCalls(); c != 1 {
		t.Errorf("refresh calls = %d, want 1: none after the refusal", c)
	}
}

func TestRefusedRenewalAfterA401HoldsAtOnce(t *testing.T) {
	t.Parallel()
	srv, base := refusedSignInCore(t, time.Hour)
	if code, body := chatAnswer(t, base); code != http.StatusOK {
		t.Fatalf("the first request: status %d: %s", code, body)
	}
	for _, token := range srv.ChatTokens() {
		srv.RevokeAccess(token)
	}
	if code, body := chatAnswer(t, base); code == http.StatusOK {
		t.Fatalf("a request with the revoked token: status %d: %s", code, body)
	}
	if c := srv.RefreshCalls(); c != 1 {
		t.Fatalf("refresh calls = %d after the 401, want 1", c)
	}
	heldForSignIn(t, base, "after the provider refused the token and its renewal")
	if a := signedInAccount(t, base); a.State != "reauth_required" || a.Health.State != "needs_login" || strings.Contains(a.Health.Why, "still works") || a.ServesUntil != nil {
		t.Errorf("account %+v, want reauth_required and needs_login with no time it serves until", a)
	}
	if n := len(srv.ChatTokens()); n != 2 {
		t.Errorf("%d requests reached the provider, want 2: none after it refused the token", n)
	}
}

func TestThreeRefusalsTakeOutAnAccountServingAfterARefusedRenewal(t *testing.T) {
	t.Parallel()
	srv, base := refusedSignInCore(t, time.Minute)
	waitForRefusedRenewal(t, base)
	for _, token := range srv.ChatTokens() {
		srv.RevokeAccess(token)
	}
	for i := range 3 {
		if code, body := chatAnswer(t, base); code == http.StatusOK {
			t.Fatalf("request %d with the revoked token: status %d: %s", i+1, code, body)
		}
	}
	reached := len(srv.ChatTokens())
	a := signedInAccount(t, base)
	if a.Health.State != "needs_login" || a.Health.Failures == nil || a.Health.Failures.Count != 3 || a.ServesUntil != nil {
		t.Errorf("account %+v after three refusals, want needs_login with 3 failures and no time it serves until", a)
	}
	if code, body := chatAnswer(t, base); code == http.StatusOK || len(srv.ChatTokens()) != reached {
		t.Errorf("a request after the take-out: status %d: %s; %d requests reached the provider, want %d", code, body, len(srv.ChatTokens()), reached)
	}
	if c := srv.RefreshCalls(); c != 1 {
		t.Errorf("refresh calls = %d, want 1: none after the refusal", c)
	}
}
