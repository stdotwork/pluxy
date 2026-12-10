package sdk

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

type leaseData struct {
	AccountID string `json:"account_id,omitempty"`
}

func TestLeaseCall(t *testing.T) {
	var answer func(c *protocol.Credential) (*protocol.Credential, error)
	ext := Extension{ID: "test/lease", Version: "0.0.0",
		Generate: func(context.Context, Call, *Stream) error { return nil },
		Lease: func(_ context.Context, call LeaseCall) (*protocol.Credential, error) {
			return answer(call.Account.Credential)
		},
	}
	if !slices.Contains(ext.operations(), protocol.OpLease) {
		t.Fatalf("operations %v do not list lease", ext.operations())
	}
	socket, _, _ := startServe(t, ext)
	stored := &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: "at-stored", RefreshToken: "rt-stored",
		ExpiresAt: 2000, RefreshAt: 1700, Data: json.RawMessage(`{"account_id":"acc","client_secret":"cs"}`)}
	call := protocol.Call{Type: protocol.TypeCall, ID: "l", Op: protocol.OpLease, Account: &protocol.Account{ID: "a", Credential: stored}}

	answer = func(c *protocol.Credential) (*protocol.Credential, error) {
		var d leaseData
		_ = json.Unmarshal(c.Data, &d)
		return CallOnly(c, d)
	}
	r := leaseReply(t, socket, call)
	if r.Type != protocol.TypeLeaseDone || r.Grant == nil || r.Grant.Credential == nil {
		t.Fatalf("got %+v, want lease.done", r.Event)
	}
	want := protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: "at-stored", ExpiresAt: 2000, Data: json.RawMessage(`{"account_id":"acc"}`)}
	if got := *r.Grant.Credential; got.Kind != want.Kind || got.AccessToken != want.AccessToken || got.RefreshToken != "" ||
		got.ExpiresAt != want.ExpiresAt || got.RefreshAt != 0 || string(got.Data) != string(want.Data) {
		t.Errorf("lease = %+v, want %+v", got, want)
	}

	for name, bad := range map[string]*protocol.Credential{
		"refresh token":         {Kind: protocol.CredentialOAuth, AccessToken: "at-stored", RefreshToken: "rt-stored"},
		"refresh token in data": {Kind: protocol.CredentialOAuth, AccessToken: "at-stored", Data: json.RawMessage(`{"r":"rt-stored"}`)},
		"other kind":            {Kind: protocol.CredentialAPIKey, APIKey: "k"},
	} {
		answer = func(*protocol.Credential) (*protocol.Credential, error) { return bad, nil }
		r := leaseReply(t, socket, call)
		if r.Type != llm.EventError || r.Error == nil || r.Error.Code != llm.CodeInternal {
			t.Errorf("%s: got %+v, want an internal error", name, r.Event)
		}
		if raw, _ := json.Marshal(r); r.Grant != nil || strings.Contains(string(raw), "rt-stored") {
			t.Errorf("%s: the reply carries the refresh token: %s", name, raw)
		}
	}

	answer = func(c *protocol.Credential) (*protocol.Credential, error) { return CallOnly(c, nil) }
	keyless := protocol.Call{Type: protocol.TypeCall, ID: "l", Op: protocol.OpLease,
		Account: &protocol.Account{ID: "a", Credential: &protocol.Credential{Kind: protocol.CredentialOAuth, RefreshToken: "rt-stored"}}}
	if r := leaseReply(t, socket, keyless); r.Error == nil || r.Error.Code != llm.CodeUnsupported || r.Error.Scope != llm.ScopeCredential {
		t.Errorf("a sign-in with no access token: got %+v, want unsupported, scope credential", r.Event)
	}
}

func leaseReply(t *testing.T, socket string, call protocol.Call) protocol.Reply {
	t.Helper()
	conn := dial(t, socket)
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	if err := protocol.WriteFrame(conn, call); err != nil {
		t.Fatal(err)
	}
	var r protocol.Reply
	if err := protocol.ReadFrame(conn, &r); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestLeaseWithoutHandler(t *testing.T) {
	ext := Extension{ID: "test/nolease", Version: "0.0.0", Generate: func(context.Context, Call, *Stream) error { return nil }}
	if slices.Contains(ext.operations(), protocol.OpLease) {
		t.Fatal("operations list lease without a handler")
	}
	socket, _, _ := startServe(t, ext)
	r := leaseReply(t, socket, protocol.Call{Type: protocol.TypeCall, ID: "l", Op: protocol.OpLease,
		Account: &protocol.Account{ID: "a", Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "k"}}})
	if r.Error == nil || r.Error.Code != llm.CodeUnsupported {
		t.Errorf("got %+v, want unsupported", r.Event)
	}
}

func TestCallOnlyKeepsAnAPIKey(t *testing.T) {
	got, err := CallOnly(&protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "k"}, struct{}{})
	if err != nil || got.Kind != protocol.CredentialAPIKey || got.APIKey != "k" || got.Data != nil {
		t.Errorf("CallOnly = %+v, %v", got, err)
	}
}

func TestUseResetCall(t *testing.T) {
	var got UseResetCall
	outcome := protocol.ResetUsed
	ext := Extension{ID: "test/reset", Version: "0.0.0",
		Generate: func(context.Context, Call, *Stream) error { return nil },
		UseReset: func(_ context.Context, call UseResetCall) (protocol.ResetResult, error) {
			got = call
			return protocol.ResetResult{Outcome: outcome, Message: "2 limits reset"}, nil
		},
	}
	if !slices.Contains(ext.operations(), protocol.OpUseReset) {
		t.Fatalf("operations %v do not list use_reset", ext.operations())
	}
	socket, _, _ := startServe(t, ext)
	call := protocol.Call{Type: protocol.TypeCall, ID: "u", Op: protocol.OpUseReset, Account: &protocol.Account{ID: "a"},
		Reset: &protocol.ResetUse{ID: "r1", RequestID: "req-12345678"}}
	r := leaseReply(t, socket, call)
	if r.Type != protocol.TypeResetResult || r.ResetResult == nil || r.ResetResult.Outcome != protocol.ResetUsed || r.ResetResult.Message != "2 limits reset" {
		t.Fatalf("got %+v, want reset.result used", r)
	}
	if got.Account.ID != "a" || got.Reset.ID != "r1" || got.Reset.RequestID != "req-12345678" {
		t.Errorf("handler call = %+v, want the account and the reset sent", got)
	}

	outcome = "spent"
	if r := leaseReply(t, socket, call); r.Error == nil || r.Error.Code != llm.CodeInternal {
		t.Errorf("an outcome outside the four: got %+v, want an internal error", r.Event)
	}
	outcome = protocol.ResetUsed
	bad := call
	bad.Reset = &protocol.ResetUse{ID: "r1", RequestID: "short"}
	if r := leaseReply(t, socket, bad); r.Error == nil || r.Error.Code != llm.CodeInvalidRequest {
		t.Errorf("a bad request id: got %+v, want invalid_request", r.Event)
	}
}

func TestUseResetWithoutHandler(t *testing.T) {
	ext := Extension{ID: "test/noreset", Version: "0.0.0", Generate: func(context.Context, Call, *Stream) error { return nil }}
	if slices.Contains(ext.operations(), protocol.OpUseReset) {
		t.Fatal("operations list use_reset without a handler")
	}
	socket, _, _ := startServe(t, ext)
	r := leaseReply(t, socket, protocol.Call{Type: protocol.TypeCall, ID: "u", Op: protocol.OpUseReset, Account: &protocol.Account{ID: "a"},
		Reset: &protocol.ResetUse{ID: "r1", RequestID: "req-12345678"}})
	if r.Error == nil || r.Error.Code != llm.CodeUnsupported {
		t.Errorf("got %+v, want unsupported", r.Event)
	}
}
