package main

import (
	"context"
	"errors"
	"testing"

	"github.com/stdotwork/pluxy/next/extensions/codex/codextest"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

func runCheck(t *testing.T, acct protocol.Account) (*protocol.CheckResult, *llm.Error) {
	t.Helper()
	res, err := check(context.Background(), sdk.CheckCall{Account: acct})
	var e *llm.Error
	if err != nil && !errors.As(err, &e) {
		t.Fatalf("check returned %v, want nil or an *llm.Error", err)
	}
	return res, e
}

func TestCheckReadsASubscriptionsUsageWithoutGenerating(t *testing.T) {
	srv := codextest.New(t)
	res, e := runCheck(t, testAccount(srv, subscription(srv.IssueToken("text"), "")))
	if e != nil || res == nil {
		t.Fatalf("check of a working sign-in: %+v %+v", res, e)
	}
	reqs := srv.Requests()
	if len(reqs) != 1 || reqs[0].Path != "/backend-api/wham/usage" {
		t.Errorf("check sent %+v, want one usage read and no generation", reqs)
	}
	if srv.RefreshCalls() != 0 {
		t.Error("check renewed the credential")
	}
}

func TestCheckReportsARefusedSignIn(t *testing.T) {
	srv := codextest.New(t)
	_, e := runCheck(t, testAccount(srv, subscription("not-a-token", "")))
	if e == nil || e.Code != llm.CodeAuth {
		t.Errorf("check of a refused sign-in gave %+v, want an auth error", e)
	}
}

func TestCheckLeavesASignInWithoutAnAccessTokenToCore(t *testing.T) {
	srv := codextest.New(t)
	_, e := runCheck(t, testAccount(srv, subscription("", "refresh")))
	if e == nil || e.Code != llm.CodeUnsupported {
		t.Errorf("check of a sign-in with no access token gave %+v, want unsupported", e)
	}
	if len(srv.Requests()) != 0 {
		t.Errorf("check sent %d requests for a sign-in with no access token", len(srv.Requests()))
	}
}

func TestCheckLeavesAKeyUnchecked(t *testing.T) {
	srv := codextest.New(t)
	settings := []byte(`{"base_url":"` + srv.URL + `"}`)
	_, e := runCheck(t, protocol.Account{ID: "k", Settings: settings, Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: srv.IssueToken("text")}})
	if e == nil || e.Code != llm.CodeUnsupported {
		t.Errorf("check of a key gave %+v, want unsupported", e)
	}
	if n := len(srv.Requests()); n != 0 {
		t.Errorf("check of a key sent %d requests, want none", n)
	}
}
