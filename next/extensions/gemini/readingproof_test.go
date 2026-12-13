package main

import (
	"context"
	"encoding/json"
	"errors"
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

func TestAReadingOfARefusedVertexAccountIsNoProof(t *testing.T) {
	srv := geminitest.New(t)
	acct := protocol.Account{ID: "reading-refused-sa", Settings: settingsFor(srv, kindVertexSA),
		Credential: &protocol.Credential{Kind: CredentialServiceAccount, Data: srv.ServiceAccount("p", false)}}
	err := generateTo(context.Background(), sdk.Call{Account: acct, Request: hello()}, &recorder{})
	var ge *llm.Error
	if !errors.As(err, &ge) || ge.Scope != llm.ScopeCredential {
		t.Fatalf("generation with a refused service account = %v, want a refusal of the credential", err)
	}
	if _, e := readQuota(acct); e == nil || e.Code != llm.CodeUnsupported {
		t.Fatalf("reading after the refusal = %+v, want unsupported so core lets a request try", e)
	}

	acct.Credential = &protocol.Credential{Kind: CredentialServiceAccount, Data: srv.ServiceAccount("p", true)}
	if err := generateTo(context.Background(), sdk.Call{Account: acct, Request: hello()}, &recorder{}); err != nil {
		t.Fatalf("generation with a working service account: %v", err)
	}
	if _, e := readQuota(acct); e != nil {
		t.Fatalf("reading after a success = %+v, want a reading", e)
	}
}
