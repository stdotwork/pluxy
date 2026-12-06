package main

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/conformance"
	"github.com/stdotwork/pluxy/next/extensions/codex/codextest"
	"github.com/stdotwork/pluxy/next/internal/host"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

func leaseOf(t *testing.T, c *protocol.Credential) *protocol.Credential {
	t.Helper()
	got, err := lease(context.Background(), sdk.LeaseCall{Account: protocol.Account{Credential: c}})
	if err != nil {
		t.Fatal(err)
	}
	if problem := protocol.LeaseProblem(c, got); problem != "" {
		t.Fatalf("the lease %s", problem)
	}
	return got
}

func leaseDataKeys(t *testing.T, c *protocol.Credential) map[string]json.RawMessage {
	t.Helper()
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(c.Data, &keys); err != nil {
		t.Fatalf("lease data %s: %v", c.Data, err)
	}
	return keys
}

func TestLeaseKeepsOnlyWhatCallsRead(t *testing.T) {
	stored := siwcCred("siwc-access", "siwc-refresh")
	stored.ExpiresAt, stored.RefreshAt = 1893456000, 1893455700
	var data map[string]any
	_ = json.Unmarshal(stored.Data, &data)
	data["account_id"] = "acct-1"
	data["login_token"] = "later-field"
	stored.Data, _ = json.Marshal(data)

	got := leaseOf(t, stored)
	if got.Kind != stored.Kind || got.AccessToken != "siwc-access" || got.ExpiresAt != stored.ExpiresAt {
		t.Errorf("lease %+v, want the stored kind, access token and expires_at", got)
	}
	keys := leaseDataKeys(t, got)
	for _, k := range []string{"client_id", "device_id", "scope", "login_token"} {
		if _, ok := keys[k]; ok {
			t.Errorf("lease data holds %s: %s", k, got.Data)
		}
	}
	for _, k := range []string{"id_token", "account_id", "siwc"} {
		if _, ok := keys[k]; !ok {
			t.Errorf("lease data lacks %s: %s", k, got.Data)
		}
	}
	a, err := accountOf(got)
	if err != nil || !a.siwc || a.planType != codextest.PlanType {
		t.Errorf("accountOf(lease) = %+v, %v", a, err)
	}
	if !isSIWC(got) {
		t.Error("the lease of a SIWC credential is not SIWC")
	}
}

func TestLeaseOfSubscriptionKeepsAccount(t *testing.T) {
	stored := subscription("access", "refresh")
	got := leaseOf(t, stored)
	want, err := accountOf(stored)
	if err != nil {
		t.Fatal(err)
	}
	have, err := accountOf(got)
	if err != nil || have != want {
		t.Errorf("accountOf(lease) = %+v, %v; want %+v", have, err, want)
	}
}

func TestLeaseWithoutAnAccessToken(t *testing.T) {
	_, err := lease(context.Background(), sdk.LeaseCall{Account: protocol.Account{
		Credential: &protocol.Credential{Kind: protocol.CredentialOAuth, RefreshToken: "refresh"}}})
	var e *llm.Error
	if !asError(err, &e) || e.Code != llm.CodeUnsupported || e.Scope != llm.ScopeCredential {
		t.Errorf("error = %v, want unsupported for the credential", err)
	}
}

func TestSIWCLeaseGeneratesWithoutRefreshing(t *testing.T) {
	manifest := conformance.BuildExtension(t, "pluxy-extension.json", ".")
	srv := codextest.New(t)
	access, refresh := srv.SIWCGrant()
	account := testAccount(srv, siwcCred(access, refresh))
	ext, err := host.Start(manifest, host.Options{Log: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ext.Stop)

	got, e := ext.Lease(context.Background(), account)
	if e != nil {
		t.Fatalf("lease failed: %+v", e)
	}
	if problem := protocol.LeaseProblem(account.Credential, got); problem != "" {
		t.Fatalf("the lease %s", problem)
	}
	account.Credential = got
	if _, e := ext.Refresh(context.Background(), account); e == nil {
		t.Error("a refresh of the SIWC lease succeeded")
	}
	s := ext.Generate(context.Background(), account, llm.Request{
		Model: "gpt-6.1-sol",
		Items: []llm.Item{{Type: llm.ItemTypeMessage, Role: llm.RoleUser, Content: []llm.Part{{Type: llm.PartText, Text: "Say hello."}}}},
	})
	defer s.Close()
	var text strings.Builder
	for {
		ev := s.Next()
		if ev.Type == llm.EventError {
			t.Fatalf("generate with the lease failed: %+v", ev.Error)
		}
		if ev.Type == llm.EventTextDelta {
			text.WriteString(ev.Delta)
		}
		if ev.Terminal() {
			break
		}
	}
	if text.String() != conformance.ReplyText {
		t.Errorf("text = %q, want %q", text.String(), conformance.ReplyText)
	}
	if srv.RefreshCalls() != 0 || len(srv.SIWCCalls()) != 0 {
		t.Errorf("the auth server saw %d refreshes and %d SIWC calls, want none", srv.RefreshCalls(), len(srv.SIWCCalls()))
	}
}
