package main

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/stdotwork/pluxy/next/wirecase/wirecasetest"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

func refusesKeyHeaders(t *testing.T, status int, seen *atomic.Int32) *httptest.Server {
	t.Helper()
	return httptest.NewServer(wirecasetest.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen.Add(1)
		for _, h := range []string{"Authorization", "X-Api-Key", "X-Goog-Api-Key"} {
			if _, ok := r.Header[h]; ok {
				t.Errorf("%s %s carries %s", r.Method, r.URL.Path, h)
			}
		}
		if status != http.StatusOK {
			w.WriteHeader(status)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"data":[{"id":"llama3"}]}`))
	})))
}

func keylessAccount(baseURL, wire string) protocol.Account {
	s, _ := json.Marshal(map[string]string{"base_url": baseURL, "wire_api": wire})
	return protocol.Account{ID: "local", Settings: s, Credential: &protocol.Credential{Kind: credentialNone}}
}

func TestAPIKeyLoginWithoutKey(t *testing.T) {
	for _, wire := range []string{"chat", "responses", "messages", "gemini"} {
		t.Run(wire, func(t *testing.T) {
			var seen atomic.Int32
			srv := refusesKeyHeaders(t, http.StatusOK, &seen)
			defer srv.Close()
			call := apiKeyCall(srv.URL+"/v1", "  ")
			call.Input["wire_api"] = wire
			grant, err := login(context.Background(), call, nil)
			if err != nil || seen.Load() != 1 {
				t.Fatalf("blank key: error %v, requests %d", err, seen.Load())
			}
			if grant.Credential == nil || grant.Credential.Kind != credentialNone || grant.Credential.APIKey != "" {
				t.Fatalf("credential = %+v, want kind none", grant.Credential)
			}
		})
	}
}

func TestAPIKeyLoginWithoutKeyRefused(t *testing.T) {
	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden} {
		var seen atomic.Int32
		srv := refusesKeyHeaders(t, status, &seen)
		_, err := login(context.Background(), apiKeyCall(srv.URL, ""), nil)
		srv.Close()
		var e *llm.Error
		if !errors.As(err, &e) || !strings.Contains(e.Message, "needs an API key") || e.Retryable {
			t.Fatalf("status %d: error %v", status, err)
		}
	}
}

func TestAPIKeyLoginWithoutKeyCloudflareChallengeIsNotAMissingKey(t *testing.T) {
	srv := httptest.NewServer(wirecasetest.Handler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Cf-Mitigated", "challenge")
		w.WriteHeader(http.StatusForbidden)
		io.WriteString(w, "<html></html>")
	})))
	defer srv.Close()
	_, err := login(context.Background(), apiKeyCall(srv.URL, ""), nil)
	var e *llm.Error
	if !errors.As(err, &e) || strings.Contains(e.Message, "needs an API key") || !strings.Contains(e.Message, "Cloudflare") {
		t.Fatalf("error %v, want the Cloudflare challenge", err)
	}
}

func TestAPIKeyLoginWithoutKeyPaymentRequiredIsNotAMissingKey(t *testing.T) {
	var seen atomic.Int32
	srv := refusesKeyHeaders(t, http.StatusPaymentRequired, &seen)
	defer srv.Close()
	_, err := login(context.Background(), apiKeyCall(srv.URL, ""), nil)
	var e *llm.Error
	if !errors.As(err, &e) || strings.Contains(e.Message, "needs an API key") {
		t.Fatalf("error %v, want the host's own payment refusal", err)
	}
}

func TestKeylessModelsAndCheckSendNoKey(t *testing.T) {
	for _, wire := range []string{"chat", "responses", "messages", "gemini"} {
		t.Run(wire, func(t *testing.T) {
			var seen atomic.Int32
			srv := refusesKeyHeaders(t, http.StatusOK, &seen)
			defer srv.Close()
			acct := keylessAccount(srv.URL+"/v1", wire)
			if _, err := listModels(context.Background(), sdk.ModelsCall{ID: "1", Account: acct}); err != nil {
				t.Fatalf("models: %v", err)
			}
			if _, err := check(context.Background(), sdk.CheckCall{ID: "2", Account: acct}); err != nil {
				t.Fatalf("check: %v", err)
			}
			if seen.Load() != 2 {
				t.Fatalf("requests = %d, want 2", seen.Load())
			}
		})
	}
}

func TestKeylessPostAndQuota(t *testing.T) {
	var seen atomic.Int32
	srv := refusesKeyHeaders(t, http.StatusOK, &seen)
	defer srv.Close()
	acct := keylessAccount(srv.URL+"/v1", "chat")
	call := sdk.Call{ID: "1", Account: acct, Request: llm.Request{Model: "m"}}
	s, wire, key, err := account(call)
	if err != nil || key != "" {
		t.Fatalf("account: key %q, error %v", key, err)
	}
	resp, err := postBody(context.Background(), call, s, wire, key, "/chat/completions", []byte(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	_, err = quota(context.Background(), sdk.QuotaCall{ID: "2", Account: acct})
	var e *llm.Error
	if !errors.As(err, &e) || e.Code != llm.CodeUnsupported || seen.Load() != 1 {
		t.Fatalf("quota: error %v, requests %d", err, seen.Load())
	}
}

func TestAccountCredentials(t *testing.T) {
	s, _ := json.Marshal(map[string]string{"base_url": "http://127.0.0.1:1/v1"})
	for name, c := range map[string]struct {
		cred *protocol.Credential
		ok   bool
	}{
		"none":       {&protocol.Credential{Kind: credentialNone}, true},
		"key":        {&protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "k"}, true},
		"empty key":  {&protocol.Credential{Kind: protocol.CredentialAPIKey}, false},
		"missing":    {nil, false},
		"other kind": {&protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: "t"}, false},
		"empty kind": {&protocol.Credential{}, false},
	} {
		_, _, _, err := account(sdk.Call{Account: protocol.Account{Settings: s, Credential: c.cred}})
		if (err == nil) != c.ok {
			t.Errorf("%s: error %v, want ok %v", name, err, c.ok)
		}
	}
}

func TestRedactorWithoutSecrets(t *testing.T) {
	r := protocol.NewRedactor(&protocol.Credential{Kind: credentialNone})
	e := r.Event(llm.Event{Type: llm.EventError, Error: &llm.Error{Message: "plain text stays"}}).Error
	if e.Message != "plain text stays" {
		t.Fatalf("message = %q", e.Message)
	}
}
