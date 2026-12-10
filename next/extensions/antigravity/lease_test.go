package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"testing"

	"github.com/stdotwork/pluxy/next/conformance"
	"github.com/stdotwork/pluxy/next/extensions/antigravity/agtest"
	"github.com/stdotwork/pluxy/next/internal/host"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

func TestLeaseKeepsOnlyTheProject(t *testing.T) {
	stored := signedIn("access", "refresh")
	stored.ExpiresAt, stored.RefreshAt = 1893456000, 1893455700
	var data map[string]any
	_ = json.Unmarshal(stored.Data, &data)
	data["later_field"] = "x"
	stored.Data, _ = json.Marshal(data)

	got, err := lease(context.Background(), sdk.LeaseCall{Account: protocol.Account{Credential: stored}})
	if err != nil {
		t.Fatal(err)
	}
	if problem := protocol.LeaseProblem(stored, got); problem != "" {
		t.Fatalf("the lease %s", problem)
	}
	if got.Kind != stored.Kind || got.AccessToken != "access" || got.ExpiresAt != stored.ExpiresAt {
		t.Errorf("lease %+v, want the stored kind, access token and expires_at", got)
	}
	if string(got.Data) != `{"project_id":"`+agtest.Project+`"}` {
		t.Errorf("lease data = %s, want only the project", got.Data)
	}
}

func TestLeaseWithoutAProjectOrAccessToken(t *testing.T) {
	for name, c := range map[string]*protocol.Credential{
		"no project":      {Kind: protocol.CredentialOAuth, AccessToken: "access", RefreshToken: "refresh"},
		"no access token": {Kind: protocol.CredentialOAuth, RefreshToken: "refresh", Data: json.RawMessage(`{"project_id":"p"}`)},
	} {
		_, err := lease(context.Background(), sdk.LeaseCall{Account: protocol.Account{Credential: c}})
		var e *llm.Error
		if !errors.As(err, &e) || e.Code != llm.CodeUnsupported || e.Scope != llm.ScopeCredential {
			t.Errorf("%s: error = %v, want unsupported for the credential", name, err)
		}
	}
}

func TestLeaseCannotRefreshAndNeverReachesTheNetwork(t *testing.T) {
	manifest := conformance.BuildExtension(t, "pluxy-extension.json", ".")
	srv := agtest.New(t)
	access, refresh := srv.Grant()
	account := protocol.Account{ID: "conformance", Settings: srv.Settings(), Credential: signedIn(access, refresh)}
	ext, err := host.Start(manifest, host.Options{Log: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ext.Stop)

	got, e := ext.Lease(context.Background(), account)
	if e != nil {
		t.Fatalf("lease failed: %+v", e)
	}
	account.Credential = got
	if _, e := ext.Refresh(context.Background(), account, protocol.RefreshScheduled); e == nil || e.Code != llm.CodeUnsupported {
		t.Errorf("refresh of the lease = %+v, want unsupported", e)
	}
	if forms := srv.TokenForms(); len(forms) != 0 {
		t.Errorf("the token endpoint saw %v, want nothing", forms)
	}
}
