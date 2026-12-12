package cred

import (
	"path/filepath"
	"testing"

	"github.com/stdotwork/pluxy/next/protocol"
)

func TestStoreReadsAKeyWithATokenPrefixAsASignInAndKeepsTheFile(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "credentials")
	backend := FileBackend{Dir: dir}
	store, err := openStore(t, backend)
	if err != nil {
		t.Fatal(err)
	}
	const token = "sk-ant-oat01-made-up-token-0123456789"
	store.UseShapes(func(extension string) *protocol.CredentialShape {
		if extension != provID {
			return nil
		}
		return &protocol.CredentialShape{TokenPrefixes: []string{"sk-ant-oat"}}
	})
	for id, key := range map[string]string{"token": token, "key": "sk-ant-api03-made-up-key-0123456789"} {
		created, err := store.Create(Record{ID: id, Extension: provID, State: StateActive, Credential: protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: key}})
		if err != nil {
			t.Fatal(err)
		}
		if wantOAuth := id == "token"; (created.Credential.Kind == protocol.CredentialOAuth) != wantOAuth {
			t.Errorf("Create(%s) returned kind %q", id, created.Credential.Kind)
		}
	}
	if got, _ := store.Get("token"); got.Credential.Kind != protocol.CredentialOAuth || got.Credential.AccessToken != token || got.Credential.APIKey != "" {
		t.Errorf("Get(token) credential = %+v, want the token as a sign-in", got.Credential)
	}
	if got, _ := store.Get("key"); got.Credential.Kind != protocol.CredentialAPIKey {
		t.Errorf("Get(key) credential = %+v, want a key", got.Credential)
	}
	kinds := map[string]string{}
	for _, r := range store.List() {
		kinds[r.ID] = r.Credential.Kind
	}
	if kinds["token"] != protocol.CredentialOAuth || kinds["key"] != protocol.CredentialAPIKey {
		t.Errorf("List kinds = %v", kinds)
	}
	cur, _ := store.Get("token")
	next, err := store.Update("token", cur.Registration, cur.Version, func(r *Record) { r.Disabled = true })
	if err != nil {
		t.Fatal(err)
	}
	if next.Credential.Kind != protocol.CredentialOAuth {
		t.Errorf("Update returned kind %q, want the sign-in view", next.Credential.Kind)
	}
	recs, _, err := backend.Load()
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range recs {
		if r.ID == "token" && (r.Credential.Kind != protocol.CredentialAPIKey || r.Credential.APIKey != token || !r.Disabled) {
			t.Errorf("stored record after an update = %+v, want the credential as it was written", r.Credential)
		}
	}
}

func TestAHomeLeaseOfAKeyReadAsASignInDoesNotChurnTheDeviceRecord(t *testing.T) {
	m, _ := linkedManager(t, "home-1", &fakeProvider{}, Options{})
	m.store.UseShapes(func(string) *protocol.CredentialShape {
		return &protocol.CredentialShape{TokenPrefixes: []string{"sk-ant-oat"}}
	})
	leased := Record{ID: "work", Extension: provID, Credential: protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "sk-ant-oat01-made-up-token-0123456789"}}
	first, err := m.PutLeased("home-1", leased)
	if err != nil {
		t.Fatal(err)
	}
	again, err := m.PutLeased("home-1", leased)
	if err != nil {
		t.Fatal(err)
	}
	if again.Version != first.Version {
		t.Errorf("the same lease sent again moved the record from version %d to %d", first.Version, again.Version)
	}
}
