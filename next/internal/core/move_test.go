package core

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/cred"
	"github.com/stdotwork/pluxy/next/protocol"
)

func movedAccount(id string, c protocol.Credential) lentAccount {
	return lentAccount{ID: id, Extension: "example/oauth", Credential: c}
}

func TestMoveRecordKeepsTheRefreshTokenThatLendingWouldStrip(t *testing.T) {
	rec, err := moveRecord(movedAccount("mine", protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: "a", RefreshToken: "r"}))
	if err != nil {
		t.Fatal(err)
	}
	if rec.Credential.RefreshToken != "r" || rec.ID != "mine" || rec.Extension != "example/oauth" {
		t.Fatalf("moveRecord = %+v", rec)
	}
}

func TestMoveRecordRefusesWhatHoldsNoSignIn(t *testing.T) {
	for name, a := range map[string]lentAccount{
		"no ID":         {Extension: "example/oauth", Credential: protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: "a"}},
		"no extension":  {ID: "mine", Credential: protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: "a"}},
		"no credential": movedAccount("mine", protocol.Credential{}),
		"no secret":     movedAccount("mine", protocol.Credential{Kind: protocol.CredentialOAuth}),
	} {
		if _, err := moveRecord(a); err == nil {
			t.Errorf("%s: moveRecord accepted it", name)
		}
	}
	if _, err := moveRecord(movedAccount("mine", protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "k"})); err != nil {
		t.Errorf("an API key: %v", err)
	}
	if _, err := moveRecord(lentAccount{ID: "mine", Extension: "example/oauth", Label: strings.Repeat("x", 300),
		Credential: protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "k"}}); err == nil {
		t.Error("an overlong label was accepted")
	}
}

func backupJSON(t *testing.T, change func(map[string]any)) json.RawMessage {
	t.Helper()
	r := map[string]any{"format": 0, "id": "work", "extension": "example/oauth", "registration": "reg", "version": 1,
		"state": "active", "account": map[string]any{"id": "work"},
		"credential": map[string]any{"kind": "oauth", "access_token": "a", "refresh_token": "r"}}
	change(r)
	b, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestBackupRecordChecksEachRecordAsAMovedAccount(t *testing.T) {
	if _, err := backupRecord(1, backupJSON(t, func(map[string]any) {})); err != nil {
		t.Fatalf("a good record: %v", err)
	}
	for name, change := range map[string]func(map[string]any){
		"lent by a home":    func(r map[string]any) { r["home"] = "home-1" },
		"invalid ID":        func(r map[string]any) { r["id"] = "bad id!" },
		"no extension":      func(r map[string]any) { r["extension"] = "" },
		"overlong label":    func(r map[string]any) { r["label"] = strings.Repeat("x", 300) },
		"identity too big":  func(r map[string]any) { r["identity"] = bigIdentity() },
		"no secret":         func(r map[string]any) { r["credential"] = map[string]any{"kind": "oauth"} },
		"bad routing field": func(r map[string]any) { r["account"] = map[string]any{"max_concurrency": -1} },
	} {
		if _, err := backupRecord(1, backupJSON(t, change)); !errors.Is(err, cred.ErrInvalid) {
			t.Errorf("%s: %v, want invalid", name, err)
		}
	}
}

func bigIdentity() map[string]string {
	id := map[string]string{}
	for i := range protocol.MaxIdentityFields + 1 {
		id[fmt.Sprintf("field%d", i)] = "x"
	}
	return id
}
