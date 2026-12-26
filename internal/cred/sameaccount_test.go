package cred

import (
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

func TestSigningInToAStoredAccountAgainAddsNoSecondAccount(t *testing.T) {
	who := map[string]string{"email": "jane@example.test", "account_id": "u-1"}
	p := &immediateLoginProvider{fakeProvider: &fakeProvider{}, grant: grantLabelled("jane@example.test", who)}
	m := loginManager(t, p)
	if v := runLoginTo(t, m, LoginRequest{Account: route.Account{ID: "work"}, Label: "Work"}); v.State != LoginDone {
		t.Fatalf("first sign-in ended %+v", v)
	}

	p.grant = grantLabelled("Jane@Example.test", map[string]string{"email": "JANE@example.test", "account_id": "u-1"})
	p.grant.Credential.AccessToken = "access-new"
	v := runLoginTo(t, m, LoginRequest{Account: route.Account{ID: "again"}})
	if v.State != LoginFailed || v.Error == nil || v.Error.Code != CodeSameAccount || v.SameAs != "work" {
		t.Fatalf("a second sign-in to the same account ended %+v, want failed with same_account naming work", v)
	}
	if len(m.Records()) != 1 {
		t.Fatalf("there are %d accounts, want the one", len(m.Records()))
	}
	if r, _ := m.store.Get("work"); r.Credential.AccessToken == "access-new" {
		t.Fatal("the stored account changed before anyone asked to update it")
	}

	done, err := m.UpdateFromLogin(v.ID)
	if err != nil || done.State != LoginDone || done.Account != "work" || done.Error != nil || done.SameAs != "" {
		t.Fatalf("updating from the sign-in = %+v, %v; want done for work", done, err)
	}
	r, _ := m.store.Get("work")
	if r.Credential.AccessToken != "access-new" || r.Label != "Work" || len(m.Records()) != 1 {
		t.Errorf("after the update: token %q, label %q, %d accounts; want the new token on work, its name kept", r.Credential.AccessToken, r.Label, len(m.Records()))
	}
	if _, err := m.UpdateFromLogin(v.ID); !errors.Is(err, ErrConflict) {
		t.Errorf("updating twice from one sign-in gave %v, want a conflict", err)
	}
}

func TestAnotherAccountOfTheSameProviderIsAdded(t *testing.T) {
	p := &immediateLoginProvider{fakeProvider: &fakeProvider{}, grant: grantLabelled("jane@example.test", map[string]string{"email": "jane@example.test"})}
	m := loginManager(t, p)
	runLoginTo(t, m, LoginRequest{Account: route.Account{ID: "jane"}})
	p.grant = grantLabelled("joe@example.test", map[string]string{"email": "joe@example.test"})
	if v := runLoginTo(t, m, LoginRequest{Account: route.Account{ID: "joe"}}); v.State != LoginDone {
		t.Fatalf("a sign-in to another account ended %+v, want done", v)
	}
	if len(m.Records()) != 2 {
		t.Errorf("there are %d accounts, want 2", len(m.Records()))
	}
}

func TestIdentitiesDecideOverASharedToken(t *testing.T) {
	p := &immediateLoginProvider{fakeProvider: &fakeProvider{}, grant: grantLabelled("x", map[string]string{"subject": "one"})}
	m := loginManager(t, p)
	runLoginTo(t, m, LoginRequest{Account: route.Account{ID: "one"}})
	p.grant = grantLabelled("x", map[string]string{"subject": "two"})
	if v := runLoginTo(t, m, LoginRequest{Account: route.Account{ID: "two"}}); v.State != LoginDone {
		t.Fatalf("a sign-in to another identity with the same token ended %+v, want done", v)
	}
}

func TestTheSameKeyTwiceIsCaught(t *testing.T) {
	key := &protocol.Grant{Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "sk-same"}}
	p := &immediateLoginProvider{fakeProvider: &fakeProvider{}, grant: key}
	m := loginManager(t, p)
	runLoginTo(t, m, LoginRequest{Account: route.Account{ID: "first"}})
	if v := runLoginTo(t, m, LoginRequest{Account: route.Account{ID: "second"}}); v.Error == nil || v.Error.Code != CodeSameAccount || v.SameAs != "first" {
		t.Fatalf("the same key added again ended %+v, want same_account naming first", v)
	}
	p.grant = &protocol.Grant{Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "sk-other"}}
	if v := runLoginTo(t, m, LoginRequest{Account: route.Account{ID: "third"}}); v.State != LoginDone {
		t.Fatalf("another key ended %+v, want done", v)
	}
}

func TestAHeldSignInIsDroppedWithItsLogin(t *testing.T) {
	p := &immediateLoginProvider{fakeProvider: &fakeProvider{}, grant: grantLabelled("jane@example.test", map[string]string{"email": "jane@example.test"})}
	m := loginManager(t, p)
	now := time.Now()
	m.now = func() time.Time { return now }
	runLoginTo(t, m, LoginRequest{Account: route.Account{ID: "work"}})
	v := runLoginTo(t, m, LoginRequest{Account: route.Account{ID: "again"}})
	now = now.Add(loginKeep + time.Minute)
	runLoginTo(t, m, LoginRequest{Account: route.Account{ID: "third"}})
	if _, err := m.UpdateFromLogin(v.ID); err == nil {
		t.Error("a sign-in kept past its time still updated the account")
	}
}

func TestTheSameKeyForAnotherServerIsAnotherAccount(t *testing.T) {
	keyAt := func(baseURL string) *protocol.Grant {
		return &protocol.Grant{Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "ollama"},
			Settings: json.RawMessage(`{"base_url":"` + baseURL + `"}`)}
	}
	p := &immediateLoginProvider{fakeProvider: &fakeProvider{}, grant: keyAt("http://10.0.0.1:11434/v1")}
	m := loginManager(t, p)
	runLoginTo(t, m, LoginRequest{Account: route.Account{ID: "ollama-a"}})

	p.grant = keyAt("http://10.0.0.2:11434/v1")
	if v := runLoginTo(t, m, LoginRequest{Account: route.Account{ID: "ollama-b"}}); v.State != LoginDone {
		t.Fatalf("the same key for another server ended %+v, want a second account", v)
	}
	p.grant = keyAt("http://10.0.0.1:11434/v1")
	if v := runLoginTo(t, m, LoginRequest{Account: route.Account{ID: "ollama-c", ProxyURL: "socks5://127.0.0.1:1080"}}); v.State != LoginDone {
		t.Fatalf("the same key and server through another proxy ended %+v, want a third account", v)
	}
	if v := runLoginTo(t, m, LoginRequest{Account: route.Account{ID: "ollama-d"}}); v.Error == nil || v.Error.Code != CodeSameAccount || v.SameAs != "ollama-a" {
		t.Fatalf("the same key for the same server ended %+v, want same_account naming ollama-a", v)
	}
	if n := len(m.Records()); n != 3 {
		t.Errorf("there are %d accounts, want 3", n)
	}
}

func TestTwoSignInsToOneAccountAtOnceAddOne(t *testing.T) {
	t.Parallel()
	for i := range 100 {
		p := &immediateLoginProvider{fakeProvider: &fakeProvider{}, grant: grantLabelled("jane@example.test", map[string]string{"email": "jane@example.test"})}
		m := loginManager(t, p)
		var wg sync.WaitGroup
		for _, id := range []string{"click-1", "click-2"} {
			wg.Go(func() { runLoginTo(t, m, LoginRequest{Account: route.Account{ID: id}}) })
		}
		wg.Wait()
		if n := len(m.Records()); n != 1 {
			t.Fatalf("run %d: two sign-ins to one account at once added %d accounts, want 1", i, n)
		}
	}
}
