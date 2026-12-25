package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/extensions/claude/claudetest"
	"github.com/stdotwork/pluxy/sdk"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

const plainMessagesBody = `{"model":"claude-haiku-5-5","max_tokens":20,"messages":[{"role":"user","content":"hi"}]}`

func postOnce(t *testing.T, srv *claudetest.Server, cred *protocol.Credential, body string) *llm.Error {
	t.Helper()
	s, err := readSettings(srv.Settings(""))
	if err != nil {
		t.Fatal(err)
	}
	call := sdk.Call{
		Account: protocol.Account{ID: "a", Credential: cred},
		Request: llm.Request{Model: "claude-haiku-5-5", Native: &llm.Native{Format: llm.FormatAnthropicMessages}},
	}
	resp, err := post(context.Background(), call, s, "/v1/messages", []byte(body), true, false, &sdk.Stream{})
	if err == nil {
		resp.Body.Close()
		return nil
	}
	var e *llm.Error
	if !errors.As(err, &e) {
		t.Fatalf("post: %v", err)
	}
	return e
}

func TestSubscriptionRefusalOfOtherClientsCoolsNothing(t *testing.T) {
	srv := claudetest.New(t)
	srv.ClaudeCodeOnly = true
	access, refresh := srv.Grant()
	for _, c := range []struct {
		name string
		cred *protocol.Credential
	}{
		{"sign-in", &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: access, RefreshToken: refresh}},
		{"setup token", &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: srv.SetupToken()}},
		{"setup token stored as a key", &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: srv.SetupToken()}},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := postOnce(t, srv, c.cred, plainMessagesBody)
			if e == nil {
				t.Fatal("the fake answered a request that is not Claude Code's")
			}
			if e.Code != llm.CodeInvalidRequest || e.Scope != llm.ScopeRequest || e.Status != http.StatusBadRequest ||
				e.Retryable || e.RetryAfterMS != 0 || e.QuotaWindowMinutes != 0 {
				t.Errorf("refusal = %+v, want invalid_request, request scope, status 400, not retryable, no wait", e)
			}
			if !strings.Contains(e.Message, "Claude Code") || !strings.Contains(e.Message, "API key") {
				t.Errorf("message %q does not say to use Claude Code or an API key account", e.Message)
			}
			body := `{"model":"claude-haiku-5-5","max_tokens":20,"system":"` + claudetest.ClaudeCodeSystem + `","messages":[{"role":"user","content":"hi"}]}`
			if e := postOnce(t, srv, c.cred, body); e != nil {
				t.Errorf("a Claude Code request failed: %+v", e)
			}
		})
	}
}

func TestRealLimitsOnSubscriptionsStillCool(t *testing.T) {
	for _, c := range []struct {
		name    string
		headers map[string]string
		api     bool
		code    string
		scope   string
	}{
		{"api key", nil, true, llm.CodeRateLimit, llm.ScopeModel},
		{"retry after", map[string]string{"Retry-After": "30"}, false, llm.CodeRateLimit, llm.ScopeModel},
		{"plan window used up", map[string]string{"Anthropic-Ratelimit-Unified-Status": "rejected", "Anthropic-Ratelimit-Unified-5h-Status": "rejected"}, false, llm.CodeQuota, llm.ScopeCredential},
		{"plan windows allowed", map[string]string{"Anthropic-Ratelimit-Unified-Status": "allowed", "Anthropic-Ratelimit-Unified-5h-Status": "allowed"}, false, llm.CodeRateLimit, llm.ScopeModel},
	} {
		t.Run(c.name, func(t *testing.T) {
			srv := claudetest.New(t)
			srv.Messages = func(w http.ResponseWriter, r *http.Request, req claudetest.Request) {
				for k, v := range c.headers {
					w.Header().Set(k, v)
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusTooManyRequests)
				io.WriteString(w, `{"type":"error","error":{"type":"rate_limit_error","message":"Error"}}`)
			}
			access, refresh := srv.Grant()
			cred := &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: access, RefreshToken: refresh}
			if c.api {
				cred = &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: srv.IssueKey()}
			}
			e := postOnce(t, srv, cred, plainMessagesBody)
			if e == nil || e.Code != c.code || e.Scope != c.scope || e.Status != http.StatusTooManyRequests {
				t.Errorf("got %+v, want %s with scope %s and status 429", e, c.code, c.scope)
			}
		})
	}
}
