package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/extensions/claude/claudetest"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

func TestSetupTokenIsSentAsOAuthToken(t *testing.T) {
	srv := claudetest.New(t)
	token := srv.SetupToken()
	s, err := readSettings(srv.Settings(""))
	if err != nil {
		t.Fatal(err)
	}
	call := sdk.Call{
		Account: protocol.Account{ID: "a", Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: token}},
		Request: llm.Request{Model: "claude-test", Native: &llm.Native{Format: llm.FormatAnthropicMessages,
			Headers: map[string]string{"anthropic-beta": "claude-code-20250219,interleaved-thinking-2025-05-14"}}},
	}
	resp, err := post(context.Background(), call, s, "/v1/messages", []byte(`{"model":"claude-test","max_tokens":5,"messages":[{"role":"user","content":"hi"}]}`), true, false, &sdk.Stream{})
	if err != nil {
		t.Fatalf("the fake refused the request: %v", err)
	}
	resp.Body.Close()
	got := srv.Requests()[0].Header
	if got.Get("Authorization") != "Bearer "+token || got.Get("X-Api-Key") != "" {
		t.Errorf("Authorization = %q, X-Api-Key = %q; want the token as a bearer token only", got.Get("Authorization"), got.Get("X-Api-Key"))
	}
	if v := got.Get("Anthropic-Beta"); v != "claude-code-20250219,interleaved-thinking-2025-05-14,"+oauthBeta {
		t.Errorf("Anthropic-Beta = %q, want the client's betas, then the OAuth beta", v)
	}
}

func TestSetupTokenLoginKeepsTokenUnchecked(t *testing.T) {
	srv := claudetest.New(t)
	for _, method := range []string{"setup_token", "api_key"} {
		token := srv.SetupToken()
		g, err := login(context.Background(), sdk.LoginCall{Method: method, Account: protocol.Account{ID: "a", Settings: srv.Settings("")},
			Input: map[string]string{method: "  " + token + "\n"}}, nil)
		if err != nil {
			t.Fatalf("%s: %v", method, err)
		}
		if c := g.Credential; c == nil || c.Kind != protocol.CredentialOAuth || c.AccessToken != token || c.APIKey != "" || c.RefreshToken != "" || c.ExpiresAt != 0 {
			t.Errorf("%s: credential = %+v, want the trimmed token as a subscription's access token, with nothing to renew", method, g.Credential)
		}
	}
	if n := srv.ModelRequests() + len(srv.OAuthRequests()) + len(srv.Requests()); n != 0 {
		t.Errorf("the logins sent %d requests, want none", n)
	}
}

func TestLoginMethodsDeclareWhetherTheyAddASubscriptionOrAKey(t *testing.T) {
	got := map[string]string{}
	for _, m := range loginMethods {
		got[m.Method] = m.Access
	}
	want := map[string]string{"subscription": protocol.AccessSubscription, "setup_token": protocol.AccessSubscription, "api_key": protocol.AccessKey}
	if len(got) != len(want) {
		t.Fatalf("login methods %v, want %v", got, want)
	}
	for method, access := range want {
		if got[method] != access {
			t.Errorf("method %s declares access %q, want %q", method, got[method], access)
		}
	}
}

func TestSetupTokenLoginRefusesOtherValues(t *testing.T) {
	for in, code := range map[string]string{"": llm.CodeInvalidRequest, "  ": llm.CodeInvalidRequest, "sk-ant-api03-not-a-setup-token": llm.CodeAuth} {
		_, err := setupTokenLogin(in)
		if e := llmError(t, err); e.Code != code || strings.Contains(e.Message, "not-a-setup-token") {
			t.Errorf("%q: error = %+v, want code %s without the value", in, e, code)
		}
	}
}

func TestSetupTokenLoginMethod(t *testing.T) {
	for _, m := range loginMethods {
		if m.Method == "setup_token" {
			if m.Kind != protocol.LoginAPIKey || len(m.Inputs) != 1 || m.Inputs[0].Name != "setup_token" || !m.Inputs[0].Secret {
				t.Errorf("method = %+v, want an api_key kind with one secret setup_token input", m)
			}
			return
		}
	}
	t.Error("no setup_token login method")
}

func TestCheckSetupTokenIsUnsupportedWithoutRequest(t *testing.T) {
	srv := claudetest.New(t)
	_, err := runCheck(srv, &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: srv.SetupToken()})
	if e := llmError(t, err); e.Code != llm.CodeUnsupported || e.Scope != llm.ScopeCredential {
		t.Errorf("error = %+v, want unsupported on the credential", e)
	}
	if n := srv.ModelRequests() + len(srv.Requests()); n != 0 {
		t.Errorf("the upstream got %d requests, want none", n)
	}
}

func TestQuotaSetupTokenReadsUsageOnly(t *testing.T) {
	for _, kind := range []string{protocol.CredentialOAuth, protocol.CredentialAPIKey} {
		srv := claudetest.New(t)
		token := srv.SetupToken()
		cred := &protocol.Credential{Kind: kind, AccessToken: token}
		if kind == protocol.CredentialAPIKey {
			cred = &protocol.Credential{Kind: kind, APIKey: token}
		}
		q, e := readQuota(t, protocol.Account{ID: "claude", Settings: srv.Settings(""), Credential: cred})
		if e != nil {
			t.Fatalf("%s: quota failed: %+v", kind, e)
		}
		reqs := srv.OAuthRequests()
		if len(reqs) != 1 || reqs[0].Prefix != "/api/oauth/usage" {
			t.Fatalf("%s: requests = %+v, want only GET /api/oauth/usage", kind, reqs)
		}
		if h := reqs[0].Header; h.Get("Authorization") != "Bearer "+token || h.Get("Anthropic-Beta") != oauthBeta || h.Get("X-Api-Key") != "" {
			t.Errorf("%s: usage request headers = %v, want the token as a bearer token with the OAuth beta", kind, h)
		}
		if q.Plan != "" || len(q.Limits) == 0 {
			t.Errorf("%s: quota = %+v, want the usage limits and no plan", kind, q)
		}
		var raw map[string]json.RawMessage
		if err := json.Unmarshal(q.Raw, &raw); err != nil || len(raw["usage"]) == 0 || raw["profile"] != nil {
			t.Errorf("%s: raw = %s (%v), want the usage reply only", kind, q.Raw, err)
		}
	}
}
