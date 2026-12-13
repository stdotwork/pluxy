package cred

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/route"
	"github.com/stdotwork/pluxy/next/protocol"
)

func TestSetAccountWithSeesTheCurrentRecordAndAnnouncesANewKey(t *testing.T) {
	store, err := Open(FileBackend{Dir: filepath.Join(t.TempDir(), "credentials")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Create(Record{ID: "k", Extension: "test/x", State: StateActive,
		Credential: protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "fake-old-key"}}); err != nil {
		t.Fatal(err)
	}
	m := NewManager(store, single{&fakeProvider{}}, Options{})
	t.Cleanup(m.Close)
	var announced []string
	m.OnCredentialChange(func(id string) { announced = append(announced, id) })

	var seen []string
	rotated := false
	rec, err := m.SetAccountWith("k", func(a *route.Account, cur Record) error {
		seen = append(seen, cur.Credential.APIKey)
		if !rotated {
			rotated = true
			now, _ := store.Get("k")
			if _, err := store.Update("k", now.Registration, now.Version, func(r *Record) { r.Credential.APIKey = "fake-rotated-key" }); err != nil {
				t.Fatal(err)
			}
		}
		a.Credential = &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "fake-new-key"}
		return nil
	}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"fake-old-key", "fake-rotated-key"}; !slices.Equal(seen, want) {
		t.Errorf("the change saw the credentials %v, want %v: the retry must read the record again", seen, want)
	}
	if rec.Credential.APIKey != "fake-new-key" {
		t.Errorf("the key is %q", rec.Credential.APIKey)
	}
	if !slices.Equal(announced, []string{"k"}) {
		t.Errorf("a new key announced %v, want the account's credential change once", announced)
	}
	if _, err := m.SetAccount("k", nil, nil, nil); err != nil || len(announced) != 1 {
		t.Errorf("a change without a new key announced %v (%v)", announced, err)
	}
}
