package main

import (
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/conformance"
	"github.com/stdotwork/pluxy/next/extensions/kimi/kimitest"
	"github.com/stdotwork/pluxy/next/protocol"
)

func TestConformance(t *testing.T) {
	manifest := conformance.BuildExtension(t, "pluxy-extension.json", ".")
	for _, apiKey := range []bool{false, true} {
		name := "login"
		if apiKey {
			name = "api-key"
		}
		t.Run(name, func(t *testing.T) {
			conformance.Run(t, conformance.Target{
				Manifest:     manifest,
				Prepare:      func(t *testing.T, s conformance.Scenario) conformance.Setup { return prepare(t, s, apiKey) },
				PrepareLogin: prepareLogin,
				PrepareLease: func(t *testing.T) conformance.Setup { return prepareLease(t, apiKey) },
			})
		})
	}
}

func prepare(t *testing.T, s conformance.Scenario, apiKey bool) conformance.Setup {
	t.Helper()
	srv := kimitest.New(t)
	cancelled := make(chan struct{})
	srv.Generate = func(w http.ResponseWriter, r *http.Request, req kimitest.Request) {
		switch s {
		case conformance.ScenarioText:
			text := conformance.ReplyText
			if r.Header.Get("Accept") == "text/event-stream" {
				kimitest.StreamText(w, text[:6], text[6:])
				return
			}
			kimitest.JSONText(w, text)
		case conformance.ScenarioHang:
			w.Header().Set("Content-Type", "text/event-stream")
			io.WriteString(w, `data: {"id":"k","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"role":"assistant","content":"Hold on"},"finish_reason":null}]}`+"\n\n")
			w.(http.Flusher).Flush()
			select {
			case <-r.Context().Done():
				close(cancelled)
			case <-time.After(30 * time.Second):
			}
		case conformance.ScenarioRateLimited:
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Retry-After", "20")
			w.WriteHeader(http.StatusTooManyRequests)
			io.WriteString(w, `{"error":{"message":"Rate limit reached","type":"rate_limit_reached_error"}}`)
		}
	}
	access, refresh := srv.Grant()
	if s == conformance.ScenarioAuthFailed {
		srv.Revoke(access)
	}
	cred := &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: access, RefreshToken: refresh, Data: []byte(`{"device_id":"conformance-device"}`)}
	if apiKey {
		cred = &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: access}
	}
	setup := conformance.Setup{Account: protocol.Account{ID: "conformance", Settings: srv.Settings(), Credential: cred}}
	if s == conformance.ScenarioHang {
		setup.UpstreamCancelled = cancelled
	}
	return setup
}

func prepareLease(t *testing.T, apiKey bool) conformance.Setup {
	t.Helper()
	srv := kimitest.New(t)
	srv.Generate = func(w http.ResponseWriter, r *http.Request, req kimitest.Request) {
		if r.Header.Get("Accept") == "text/event-stream" {
			kimitest.StreamText(w, conformance.ReplyText[:6], conformance.ReplyText[6:])
			return
		}
		kimitest.JSONText(w, conformance.ReplyText)
	}
	access, refresh := srv.Grant()
	cred := &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: access, RefreshToken: refresh, ExpiresAt: time.Now().Add(time.Hour).Unix(),
		Data: []byte(`{"device_id":"conformance-device"}`)}
	if apiKey {
		cred = &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: access}
	}
	return conformance.Setup{Account: protocol.Account{ID: "conformance", Settings: srv.Settings(), Credential: cred}}
}

func prepareLogin(t *testing.T, s conformance.LoginScenario, method string) conformance.LoginSetup {
	t.Helper()
	srv := kimitest.New(t)
	account := protocol.Account{ID: "conformance", Settings: srv.Settings()}
	if method == "api_key" {
		var key string
		key, _ = srv.Grant()
		if s == conformance.LoginDenied {
			key = "made-up-rejected-key"
		}
		return conformance.LoginSetup{Account: account, Input: map[string]string{"api_key": key}}
	}

	switch s {
	case conformance.LoginApproved:
		return conformance.LoginSetup{Account: account, Act: func(t *testing.T, p protocol.Prompt) map[string]string {
			if !srv.Approve(p.UserCode) {
				t.Errorf("the prompt's user code %q is not one the server issued", p.UserCode)
			}
			return nil
		}}
	case conformance.LoginDenied:
		srv.Deny = true
		return conformance.LoginSetup{Account: account, Act: func(*testing.T, protocol.Prompt) map[string]string { return nil }}
	case conformance.LoginAbandoned:
		return conformance.LoginSetup{Account: account}
	case conformance.RefreshRenewed, conformance.RefreshUnavailable:
		srv.TokenDown = s == conformance.RefreshUnavailable
		access, refresh := srv.Grant()
		account.Credential = &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: access, RefreshToken: refresh}
		return conformance.LoginSetup{Account: account}
	case conformance.RefreshRejected:
		account.Credential = &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: "kimitest-access-expired", RefreshToken: "kimitest-refresh-not-issued"}
		return conformance.LoginSetup{Account: account}
	}
	t.Fatalf("no fixture for %s with method %q", s, method)
	return conformance.LoginSetup{}
}
