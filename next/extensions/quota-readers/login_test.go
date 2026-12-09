package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/extensions/quota-readers/quotareaderstest"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

func loginCall(srv *quotareaderstest.Server, method, key string) sdk.LoginCall {
	return sdk.LoginCall{ID: "l", Method: method, Account: protocol.Account{ID: method, Settings: srv.BaseSettings()}, Input: map[string]string{"api_key": key}}
}

func TestLoginStoresTheServiceInTheSettingsAndTheKeyInTheCredential(t *testing.T) {
	for _, service := range []string{"ollama", "zai"} {
		t.Run(service, func(t *testing.T) {
			srv := quotareaderstest.New(t)
			key := srv.Key()
			g, err := login(context.Background(), loginCall(srv, service, "  "+key+"  "), nil)
			if err != nil {
				t.Fatal(err)
			}
			if g.Credential == nil || g.Credential.Kind != protocol.CredentialAPIKey || g.Credential.APIKey != key {
				t.Errorf("credential = %+v, want the trimmed API key", g.Credential)
			}
			if want := `{"service":"` + service + `"}`; string(g.Settings) != want {
				t.Errorf("settings = %s, want %s", g.Settings, want)
			}
			if want := map[string]string{"ollama": "Ollama Cloud", "zai": "Z.ai"}[service]; g.Label != want {
				t.Errorf("label = %q, want %q", g.Label, want)
			}
			if strings.Contains(string(g.Settings), key) {
				t.Errorf("settings hold the key: %s", g.Settings)
			}
			if n := len(srv.Requests()); n != 1 {
				t.Errorf("the login sent %d requests, want one", n)
			}
		})
	}
}

func TestLoginRefusesAKeyTheServiceRefuses(t *testing.T) {
	for _, service := range []string{"ollama", "zai"} {
		t.Run(service, func(t *testing.T) {
			srv := quotareaderstest.New(t)
			const key = "made-up-rejected-key"
			_, err := login(context.Background(), loginCall(srv, service, key), nil)
			e := asLLMError(t, err)
			if e.Code != llm.CodeAuth || e.Scope != llm.ScopeCredential || e.Retryable {
				t.Errorf("error = %+v, want auth on the credential, not retryable", e)
			}
			if shown, _ := json.Marshal(e); strings.Contains(string(shown), key) {
				t.Errorf("the error shows the key: %s", shown)
			}
		})
	}
}

func TestLoginRefusesAnAnswerWithNoQuotaInIt(t *testing.T) {
	srv := quotareaderstest.New(t)
	srv.Zai = &quotareaderstest.Reply{Status: http.StatusOK, Body: `{"msg":"no"}`}
	_, err := login(context.Background(), loginCall(srv, "zai", srv.Key()), nil)
	if e := asLLMError(t, err); e.Code != llm.CodeUpstream || e.Retryable {
		t.Errorf("error = %+v, want upstream, not retryable", e)
	}
}

func TestLoginReportsAnUnreachableServiceAsRetryable(t *testing.T) {
	srv := quotareaderstest.New(t)
	call := loginCall(srv, "ollama", srv.Key())
	srv.Close()
	_, err := login(context.Background(), call, nil)
	if e := asLLMError(t, err); e.Code != llm.CodeUnavailable || !e.Retryable {
		t.Errorf("error = %+v, want unavailable, retryable: nothing was sent", e)
	}
}

func TestLoginRefusesWhatCannotBeSignedIn(t *testing.T) {
	srv := quotareaderstest.New(t)
	key := srv.Key()
	t.Run("empty key", func(t *testing.T) {
		_, err := login(context.Background(), loginCall(srv, "ollama", "  "), nil)
		if e := asLLMError(t, err); e.Code != llm.CodeInvalidRequest || e.Scope != llm.ScopeRequest {
			t.Errorf("error = %+v, want invalid_request on the request", e)
		}
	})
	t.Run("unknown method", func(t *testing.T) {
		_, err := login(context.Background(), loginCall(srv, "api_key", key), nil)
		if e := asLLMError(t, err); e.Code != llm.CodeUnsupported {
			t.Errorf("error = %+v, want unsupported", e)
		}
	})
	t.Run("the other service's account", func(t *testing.T) {
		call := loginCall(srv, "zai", key)
		call.Account.Settings = srv.Settings("ollama")
		_, err := login(context.Background(), call, nil)
		if e := asLLMError(t, err); e.Code != llm.CodeInvalidRequest || e.Scope != llm.ScopeRequest {
			t.Errorf("error = %+v, want invalid_request on the request", e)
		}
	})
	t.Run("bad settings", func(t *testing.T) {
		call := loginCall(srv, "ollama", key)
		call.Account.Settings = json.RawMessage(`[`)
		_, err := login(context.Background(), call, nil)
		if e := asLLMError(t, err); e.Code != llm.CodeInvalidRequest {
			t.Errorf("error = %+v, want invalid_request", e)
		}
	})
	if n := len(srv.Requests()); n != 0 {
		t.Errorf("%d requests went out, want none", n)
	}
}

func TestEveryServiceHasOneLoginMethodThatTakesAKey(t *testing.T) {
	if len(loginMethods) != len(services) {
		t.Fatalf("%d login methods for %d services", len(loginMethods), len(services))
	}
	labels := map[string]string{"ollama": "Ollama Cloud API key", "zai": "Z.ai GLM Coding Plan API key"}
	for _, m := range loginMethods {
		if m.Kind != protocol.LoginAPIKey || m.Label != labels[m.Method] || len(m.Inputs) != 1 || m.Inputs[0].Name != "api_key" || !m.Inputs[0].Secret {
			t.Errorf("login method %+v, want an API key form labelled %q", m, labels[m.Method])
		}
	}
}
