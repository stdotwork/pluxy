package core

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/sdk/protocol"
)

func TestADeviceChecksEachLentAccountAtTheLink(t *testing.T) {
	good := lentAccount{ID: "work", Extension: "pluxy/codex", Label: "Work", Identity: map[string]string{"email": "a@b.c"},
		Credential: protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: "at", ExpiresAt: 1}}
	raw, _ := json.Marshal(good)
	r, err := lentRecord(raw)
	if err != nil || r.ID != "work" || r.Account.ID != "work" || r.Credential.AccessToken != "at" || r.Label != "Work" {
		t.Fatalf("a good lent account: %+v, %v", r, err)
	}
	long := good
	long.Label = strings.Repeat("x", 240) + "@company.example"
	long.ProviderLabel = long.Label
	raw, _ = json.Marshal(long)
	if r, err := lentRecord(raw); err != nil || r.Label != long.Label {
		t.Errorf("an account named by a long email address: %q, %v", r.Label, err)
	}
	for name, change := range map[string]func(*lentAccount){
		"bad id":              func(a *lentAccount) { a.ID = "../x" },
		"bad extension":       func(a *lentAccount) { a.Extension = "Codex" },
		"two-line label":      func(a *lentAccount) { a.Label = "a\nb" },
		"long provider label": func(a *lentAccount) { a.ProviderLabel = strings.Repeat("x", 500) },
		"empty identity":      func(a *lentAccount) { a.Identity = map[string]string{"email": ""} },
		"refresh token":       func(a *lentAccount) { a.Credential.RefreshToken = "rt" },
		"no secret":           func(a *lentAccount) { a.Credential.AccessToken = "" },
	} {
		bad := good
		bad.Identity = map[string]string{"email": "a@b.c"}
		change(&bad)
		raw, _ := json.Marshal(bad)
		if _, err := lentRecord(raw); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := lentRecord(json.RawMessage(`[1]`)); err == nil {
		t.Error("a lent account that is not an object was accepted")
	}
}

func TestAWrongClockOnlyEverLengthensALease(t *testing.T) {
	for _, tc := range []struct {
		at    int64
		ahead time.Duration
		want  int64
	}{{1000, time.Hour, 4600}, {1000, -time.Hour, 1000}, {1000, 0, 1000}, {0, time.Hour, 0}} {
		if got := expiryHere(tc.at, tc.ahead); got != tc.want {
			t.Errorf("a lease that ends at %d, the clock %s ahead, ends here at %d, want %d", tc.at, tc.ahead, got, tc.want)
		}
	}
}
