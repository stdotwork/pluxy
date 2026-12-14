package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stdotwork/pluxy/next/extensions/gemini/geminitest"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

func readQuota(acct protocol.Account) (*protocol.Quota, *llm.Error) {
	q, err := quota(context.Background(), sdk.QuotaCall{ID: "q", Account: acct})
	var e *llm.Error
	if err != nil && !errors.As(err, &e) {
		e = &llm.Error{Code: llm.CodeInternal, Message: err.Error()}
	}
	return q, e
}

func hello() llm.Request {
	return llm.Request{Model: "gemini-2.5-pro", Native: &llm.Native{Format: llm.FormatGeminiGenerate,
		Body: json.RawMessage(`{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`)}}
}

func served(acct protocol.Account) error {
	h := masked(func(ctx context.Context, call sdk.Call, _ *sdk.Stream) error {
		return generateTo(ctx, call, &recorder{})
	})
	return h(context.Background(), sdk.Call{Account: acct, Request: hello()}, nil)
}

func wantNoProof(t *testing.T, acct protocol.Account, when string) {
	t.Helper()
	if q, e := readQuota(acct); e == nil || e.Code != llm.CodeUnsupported || q != nil {
		t.Fatalf("reading %s = %+v, %+v; want unsupported, so core lets one request try the account", when, q, e)
	}
}

func TestAReadingOfARevokedKeyAsksGoogle(t *testing.T) {
	srv := geminitest.New(t)
	key := srv.IssueKey()
	acct := protocol.Account{ID: "reading-revoked-key", Settings: settingsFor(srv, kindGemini),
		Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: key}}
	if _, e := readQuota(acct); e != nil {
		t.Fatalf("reading of a working key = %+v, want a reading", e)
	}
	srv.Revoke(key)
	q, e := readQuota(acct)
	if e == nil || e.Code != llm.CodeAuth || e.Scope != llm.ScopeCredential || q != nil {
		t.Fatalf("reading of a revoked key = %+v, %+v; want auth refused on the credential", q, e)
	}
	if n := srv.ModelRequests(); n != 2 {
		t.Errorf("model list requests = %d, want one per reading", n)
	}
	if n := len(srv.Requests()); n != 0 {
		t.Errorf("readings sent %d generations, want none", n)
	}
}

func TestAReadingOfAKeyWithNoModelListNeedsAWorkingRequest(t *testing.T) {
	srv := geminitest.New(t)
	key := srv.IssueKey()
	gateway := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			http.NotFound(w, r)
			return
		}
		srv.Config.Handler.ServeHTTP(w, r)
	})
	front := httptest.NewServer(gateway)
	t.Cleanup(front.Close)
	acct := protocol.Account{ID: "reading-no-model-list", Settings: json.RawMessage(`{"base_url":"` + front.URL + `"}`),
		Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: key}}
	wantNoProof(t, acct, "before any request")
	if err := served(acct); err != nil {
		t.Fatalf("generation: %v", err)
	}
	if _, e := readQuota(acct); e != nil {
		t.Fatalf("reading after a request worked = %+v, want a reading", e)
	}
	srv.Revoke(key)
	if err := served(acct); err == nil {
		t.Fatal("generation with a revoked key worked")
	}
	wantNoProof(t, acct, "after the key was refused")
}

func freshWorkingAccounts(t *testing.T) {
	t.Helper()
	before := workingAccounts
	workingAccounts = &workStore{by: map[string]bool{}}
	t.Cleanup(func() { workingAccounts = before })
}

func TestAReadingOfAVertexAccountNeedsAWorkingRequestSinceItsLastRefusal(t *testing.T) {
	freshWorkingAccounts(t)
	srv := geminitest.New(t)
	acct := protocol.Account{ID: "reading-refused-sa", Settings: settingsFor(srv, kindVertexSA),
		Credential: &protocol.Credential{Kind: CredentialServiceAccount, Data: srv.ServiceAccount("p", false)}}
	wantNoProof(t, acct, "before any request, as after a restart")
	err := served(acct)
	var ge *llm.Error
	if !errors.As(err, &ge) || ge.Scope != llm.ScopeCredential {
		t.Fatalf("generation with a refused service account = %v, want a refusal of the credential", err)
	}
	wantNoProof(t, acct, "after the refusal")

	acct.Credential = &protocol.Credential{Kind: CredentialServiceAccount, Data: srv.ServiceAccount("p", true)}
	if err := served(acct); err != nil {
		t.Fatalf("generation with a working service account: %v", err)
	}
	if _, e := readQuota(acct); e != nil {
		t.Fatalf("reading after a success = %+v, want a reading", e)
	}
}

func TestTheHandlerWrapperRecordsARefusal(t *testing.T) {
	const id = "refusal-via-wrapper"
	workingAccounts.accepted(id)
	refuse := masked(func(context.Context, sdk.Call, *sdk.Stream) error {
		return &llm.Error{Code: llm.CodeAuth, Scope: llm.ScopeCredential, Message: "API key not valid"}
	})
	_ = refuse(context.Background(), sdk.Call{Account: protocol.Account{ID: id}}, nil)
	if workingAccounts.worked(id) {
		t.Error("a refusal through the wrapper every Gemini handler runs in left the account counted as working")
	}
}
