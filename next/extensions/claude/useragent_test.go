package main

import (
	"context"
	"net/http"
	"testing"

	"github.com/stdotwork/pluxy/next/extensions/claude/claudetest"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

const (
	userAgentBody       = `{"model":"claude-test","max_tokens":5,"messages":[{"role":"user","content":"hi"}]}`
	claudeCodeUserAgent = "claude-cli/2.1.280 (external, cli)"
)

func TestOwnRequestsCarryPluxyUserAgent(t *testing.T) {
	want := "pluxy-claude/" + version

	t.Run("token refresh", func(t *testing.T) {
		srv := claudetest.New(t)
		access, refreshToken := srv.Grant()
		_, err := refresh(context.Background(), sdk.RefreshCall{Account: protocol.Account{Settings: srv.Settings(""),
			Credential: &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: access, RefreshToken: refreshToken}}})
		if err != nil {
			t.Fatalf("refresh: %v", err)
		}
		tokens := srv.TokenRequests()
		if len(tokens) != 1 || tokens[0].Get("User-Agent") != want {
			t.Fatalf("token requests = %v, want one with User-Agent %q", tokens, want)
		}
		t.Logf("POST /v1/oauth/token headers: %v", tokens[0])
	})

	t.Run("quota", func(t *testing.T) {
		srv := claudetest.New(t)
		if _, e := readQuota(t, subscriptionAccount(srv)); e != nil {
			t.Fatalf("quota: %+v", e)
		}
		reqs := srv.OAuthRequests()
		if len(reqs) != 2 {
			t.Fatalf("requests = %+v, want usage and profile", reqs)
		}
		for _, r := range reqs {
			if got := r.Header.Get("User-Agent"); got != want {
				t.Errorf("%s User-Agent = %q, want %q", r.Prefix, got, want)
			}
			t.Logf("GET %s?%s headers: %v", r.Prefix, r.Query, r.Header)
		}
	})

	t.Run("a request translated from another client", func(t *testing.T) {
		srv := claudetest.New(t)
		s, err := readSettings(srv.Settings(""))
		if err != nil {
			t.Fatal(err)
		}
		call := sdk.Call{
			Account: protocol.Account{ID: "a", Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: srv.IssueKey()}},
			Request: llm.Request{Model: "claude-test"},
		}
		resp, err := post(context.Background(), call, s, "/v1/messages", []byte(userAgentBody), false, false, &sdk.Stream{})
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		got := srv.Requests()[0].Header
		if got.Get("User-Agent") != want {
			t.Errorf("User-Agent = %q, want %q", got.Get("User-Agent"), want)
		}
		t.Logf("POST /v1/messages headers: %v", got)
	})

	t.Run("an Anthropic client that sent no User-Agent", func(t *testing.T) {
		srv := claudetest.New(t)
		s, err := readSettings(srv.Settings(""))
		if err != nil {
			t.Fatal(err)
		}
		call := sdk.Call{
			Account: protocol.Account{ID: "a", Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: srv.IssueKey()}},
			Request: llm.Request{Model: "claude-test", Native: &llm.Native{Format: llm.FormatAnthropicMessages, Headers: map[string]string{"anthropic-version": "2023-06-01"}}},
		}
		resp, err := post(context.Background(), call, s, "/v1/messages", []byte(userAgentBody), true, false, &sdk.Stream{})
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if got := srv.Requests()[0].Header.Get("User-Agent"); got != want {
			t.Errorf("User-Agent = %q, want %q", got, want)
		}
	})
}

func TestPassedThroughClientKeepsItsOwnUserAgent(t *testing.T) {
	srv := claudetest.New(t)
	s, err := readSettings(srv.Settings(""))
	if err != nil {
		t.Fatal(err)
	}
	access, _ := srv.Grant()
	headers := map[string]string{
		"x-app":          "cli",
		"user-agent":     claudeCodeUserAgent,
		"anthropic-beta": "claude-code-20250219,interleaved-thinking-2025-05-14",
	}
	call := sdk.Call{
		Account: protocol.Account{ID: "a", Credential: &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: access}},
		Request: llm.Request{Model: "claude-test", Native: &llm.Native{Format: llm.FormatAnthropicMessages, Headers: headers}},
	}
	resp, err := post(context.Background(), call, s, "/v1/messages", []byte(userAgentBody), true, false, &sdk.Stream{})
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	got := srv.Requests()[0].Header
	for name, want := range map[string]string{"User-Agent": claudeCodeUserAgent, "X-App": "cli"} {
		if got.Get(name) != want {
			t.Errorf("%s = %q, want the client's %q", name, got.Get(name), want)
		}
	}
	t.Logf("POST /v1/messages headers: %v", got)
}

func TestUserAgentTransportLeavesTheCallersRequestAlone(t *testing.T) {
	var seen string
	next := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		seen = r.Header.Get("User-Agent")
		return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody, Request: r}, nil
	})
	req, err := http.NewRequest(http.MethodGet, "http://example.test/", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := defaultUserAgent{next: next}.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if seen != userAgent || req.Header.Get("User-Agent") != "" {
		t.Errorf("the transport sent %q and left the caller's request with %q; want %q sent and the request unchanged", seen, req.Header.Get("User-Agent"), userAgent)
	}
}
