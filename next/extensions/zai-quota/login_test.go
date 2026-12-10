package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/quotereader"
	"github.com/stdotwork/pluxy/next/quotereader/quotereadertest"
	"github.com/stdotwork/pluxy/next/sdk"
)

func loginCall(srv *quotereadertest.Server, method, key string) sdk.LoginCall {
	return sdk.LoginCall{ID: "l", Method: method, Account: protocol.Account{ID: "a", Settings: srv.Settings()}, Input: map[string]string{"api_key": key}}
}

func login(ctx context.Context, call sdk.LoginCall) (*protocol.Grant, error) {
	return ext.Login(ctx, call, nil)
}

func TestLoginKeepsTheKeyInTheCredentialAndNamesTheAccountAfterTheService(t *testing.T) {
	srv := quotereadertest.New(t)
	key := srv.Key()
	g, err := login(context.Background(), loginCall(srv, quotereader.LoginMethod, "  "+key+"  "))
	if err != nil {
		t.Fatal(err)
	}
	if g.Credential == nil || g.Credential.Kind != protocol.CredentialAPIKey || g.Credential.APIKey != key {
		t.Errorf("credential = %+v, want the trimmed API key", g.Credential)
	}
	if len(g.Settings) != 0 {
		t.Errorf("settings = %s, want none", g.Settings)
	}
	if g.Label != "Z.ai" {
		t.Errorf("label = %q, want %q", g.Label, "Z.ai")
	}
	if n := len(srv.Requests()); n != 1 {
		t.Errorf("the login sent %d requests, want one", n)
	}
}

func TestLoginRefusesAKeyTheServiceRefuses(t *testing.T) {
	srv := quotereadertest.New(t)
	const key = "made-up-rejected-key"
	_, err := login(context.Background(), loginCall(srv, quotereader.LoginMethod, key))
	e := asLLMError(t, err)
	if e.Code != llm.CodeAuth || e.Scope != llm.ScopeCredential || e.Retryable {
		t.Errorf("error = %+v, want auth on the credential, not retryable", e)
	}
	if shown, _ := json.Marshal(e); strings.Contains(string(shown), key) {
		t.Errorf("the error shows the key: %s", shown)
	}
}

func TestTheLoginMethodTakesAKey(t *testing.T) {
	if len(ext.LoginMethods) != 1 {
		t.Fatalf("%d login methods, want one", len(ext.LoginMethods))
	}
	m := ext.LoginMethods[0]
	if m.Method != quotereader.LoginMethod || m.Kind != protocol.LoginAPIKey || m.Label != "Z.ai GLM Coding Plan API key" || len(m.Inputs) != 1 || m.Inputs[0].Name != "api_key" || !m.Inputs[0].Secret {
		t.Errorf("login method %+v, want an API key form labelled %q", m, "Z.ai GLM Coding Plan API key")
	}
}

func TestLoginRefusesAnAnswerWithNoQuotaInIt(t *testing.T) {
	srv := quotereadertest.New(t)
	srv.Zai = &quotereadertest.Reply{Status: http.StatusOK, Body: `{"msg":"no"}`}
	_, err := login(context.Background(), loginCall(srv, quotereader.LoginMethod, srv.Key()))
	if e := asLLMError(t, err); e.Code != llm.CodeUpstream || e.Retryable {
		t.Errorf("error = %+v, want upstream, not retryable", e)
	}
}
