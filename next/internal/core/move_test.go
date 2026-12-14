package core

import (
	"strings"
	"testing"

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
