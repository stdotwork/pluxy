package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/extensions/claude/claudetest"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
	"github.com/stdotwork/pluxy/next/sdk/sdktest"
)

func refreshAnswering(t *testing.T, status int, body string) error {
	t.Helper()
	t.Setenv(protocol.EnvTestLoginHosts, "1")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	settings, _ := json.Marshal(map[string]string{"token_url": srv.URL + "/v1/oauth/token"})
	_, err := refresh(context.Background(), sdk.RefreshCall{Account: protocol.Account{Settings: settings,
		Credential: &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: "a", RefreshToken: "r"}}})
	return err
}

func TestRefreshRefusedForAHeldAccountIsAccountClosed(t *testing.T) {
	for _, c := range []struct {
		name   string
		status int
		body   string
		appeal string
	}{
		{"invalid_grant", 400, `{"error":"invalid_grant","error_description":"account_on_hold","error_uri":"https://claude.ai/restricted?ref=TS-1"}`, "https://claude.ai/restricted?ref=TS-1"},
		{"access_denied", 403, `{"error":"access_denied","error_description":"account_on_hold","error_uri":"https://claude.ai/restricted"}`, "https://claude.ai/restricted"},
		{"unauthorized", 401, `{"error":"invalid_grant","error_description":"account_on_hold"}`, holdAppealURL},
		{"another host", 400, `{"error":"invalid_grant","error_description":"account_on_hold","error_uri":"https://appeal.example/restricted"}`, holdAppealURL},
		{"a port", 400, `{"error":"invalid_grant","error_description":"account_on_hold","error_uri":"https://claude.ai:8443/restricted"}`, holdAppealURL},
		{"user info", 400, `{"error":"invalid_grant","error_description":"account_on_hold","error_uri":"https://claude.ai@appeal.example/restricted"}`, holdAppealURL},
		{"plain http", 400, `{"error":"invalid_grant","error_description":"account_on_hold","error_uri":"http://claude.ai/restricted"}`, holdAppealURL},
	} {
		t.Run(c.name, func(t *testing.T) {
			var e *llm.Error
			if !errors.As(refreshAnswering(t, c.status, c.body), &e) {
				t.Fatal("the refusal was not an llm error")
			}
			if e.Code != llm.CodeAccountClosed || e.Scope != llm.ScopeCredential || e.Retryable || e.ProviderCode != "account_on_hold" {
				t.Fatalf("error = %+v, want a terminal account_closed on the credential", e)
			}
			if !strings.Contains(e.Message, "on hold") || !strings.HasSuffix(e.Message, c.appeal) {
				t.Errorf("message %q does not say the account is on hold and end with %q", e.Message, c.appeal)
			}
		})
	}
}

func TestRefreshRefusedForOtherReasonsIsNotAHold(t *testing.T) {
	for _, c := range []struct {
		name   string
		status int
		body   string
		code   string
	}{
		{"revoked grant", 400, `{"error":"invalid_grant","error_description":"Refresh token not found or invalid"}`, llm.CodeAuth},
		{"a hold named on a rate limit", 429, `{"error":"rate_limit_error","error_description":"account_on_hold"}`, llm.CodeRateLimit},
		{"a hold named on a server error", 500, `{"error":"server_error","error_description":"account_on_hold"}`, llm.CodeUnavailable},
		{"another error naming a hold", 400, `{"error":"invalid_request","error_description":"account_on_hold"}`, llm.CodeUpstream},
	} {
		t.Run(c.name, func(t *testing.T) {
			var e *llm.Error
			if !errors.As(refreshAnswering(t, c.status, c.body), &e) || e.Code != c.code {
				t.Fatalf("error = %+v, want code %s", e, c.code)
			}
		})
	}
}

func TestRefreshAgainstTheFakeForAHeldAccount(t *testing.T) {
	srv := claudetest.New(t)
	access, refreshToken := srv.Grant()
	srv.HoldRefresh = true
	_, err := refresh(context.Background(), sdk.RefreshCall{Account: protocol.Account{Settings: srv.Settings(""),
		Credential: &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: access, RefreshToken: refreshToken}}})
	sdktest.WantError(t, err, llm.CodeAccountClosed, false)
	if got := srv.Renewals(); got != 0 {
		t.Errorf("renewals = %d, want 0: the hold spends no refresh token", got)
	}
}
