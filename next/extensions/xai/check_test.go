package main

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/extensions/xai/xaitest"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

func runCheck(srv *xaitest.Server, cred *protocol.Credential) (*protocol.CheckResult, error) {
	return check(context.Background(), sdk.CheckCall{Account: protocol.Account{ID: "a", Settings: srv.Settings(), Credential: cred}})
}

func checkError(t *testing.T, err error) *llm.Error {
	t.Helper()
	var e *llm.Error
	if !errors.As(err, &e) {
		t.Fatalf("error = %v, want an *llm.Error", err)
	}
	return e
}

func TestCheckAPIKeyListsModels(t *testing.T) {
	srv := xaitest.New(t)
	res, err := runCheck(srv, &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: srv.Key()})
	if err != nil {
		t.Fatal(err)
	}
	if res == nil || res.Detail != "the upstream lists 2 models" {
		t.Errorf("result = %+v, want the upstream lists 2 models", res)
	}
	if n := srv.ModelRequests(); n != 1 {
		t.Errorf("model list requests = %d, want 1", n)
	}
	if n := len(srv.Requests()); n != 0 {
		t.Errorf("the check sent %d Responses requests, want none", n)
	}
}

func TestCheckRefusedKey(t *testing.T) {
	srv := xaitest.New(t)
	const key = "xaitest-key-not-issued"
	_, err := runCheck(srv, &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: key})
	if e := checkError(t, err); e.Code != llm.CodeAuth || e.Scope != llm.ScopeCredential || strings.Contains(e.Message, key) {
		t.Errorf("error = %+v, want auth on the credential without the key", e)
	}
}

func TestCheckLoginReadsBillingWithoutGenerating(t *testing.T) {
	srv := xaitest.New(t)
	access, refresh := srv.Grant()
	res, err := runCheck(srv, &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: access, RefreshToken: refresh})
	if err != nil || res == nil {
		t.Fatalf("check of a working sign-in: %v", err)
	}
	reqs := srv.Requests()
	if len(reqs) != 1 || reqs[0].Method != "GET" || reqs[0].Path != "/v1/billing" || srv.ModelRequests() != 0 {
		t.Errorf("the check sent %+v and %d model requests, want one billing read", reqs, srv.ModelRequests())
	}
	srv.Revoke(access)
	_, err = runCheck(srv, &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: access, RefreshToken: refresh})
	if e := checkError(t, err); e.Code != llm.CodeAuth {
		t.Errorf("check of a revoked sign-in gave %+v, want auth", e)
	}
	_, err = runCheck(srv, &protocol.Credential{Kind: protocol.CredentialOAuth, RefreshToken: refresh})
	if e := checkError(t, err); e.Code != llm.CodeUnsupported {
		t.Errorf("check of a sign-in with no access token gave %+v, want unsupported", e)
	}
}

func TestCheckUnreachable(t *testing.T) {
	srv := xaitest.New(t)
	key := srv.Key()
	srv.Close()
	_, err := runCheck(srv, &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: key})
	if e := checkError(t, err); e.Code != llm.CodeUnavailable || e.Scope != llm.ScopeEndpoint {
		t.Errorf("error = %+v, want unavailable on the endpoint", e)
	}
}
