package cred

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

const oldKey, newKey = "fake-old-key", "fake-new-key"

func keyManager(t *testing.T) *Manager {
	t.Helper()
	m, _ := emptyManager(t, &fakeProvider{}, Options{})
	if err := m.SetLeaseHome("home-1"); err != nil {
		t.Fatal(err)
	}
	r := ownSignIn("mine", "")
	r.Credential = protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: oldKey}
	if _, err := m.Create(r); err != nil {
		t.Fatal(err)
	}
	return m
}

func startMove(t *testing.T, m *Manager) {
	t.Helper()
	if _, err := m.StartMove("mine", "home-1", "move-a"); err != nil {
		t.Fatal(err)
	}
}

func setKey(m *Manager, key string, also func(*route.Account), label *string) (Record, error) {
	return m.SetAccount("mine", func(a *route.Account) error {
		a.Credential = &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: key}
		if also != nil {
			also(a)
		}
		return nil
	}, nil, label)
}

func wantKeyKeptForTheMove(t *testing.T, m *Manager, err error) {
	t.Helper()
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("replacing the key during a pending move: %v, want a conflict", err)
	}
	if !strings.Contains(err.Error(), "replace the key on your home") || strings.Contains(err.Error(), "pluxy account login") {
		t.Errorf("the refusal does not send the new key to the home, or offers a sign-in here instead: %v", err)
	}
	for _, key := range []string{oldKey, newKey} {
		if strings.Contains(err.Error(), key) {
			t.Errorf("the refusal shows a key: %v", err)
		}
	}
	rec, err := m.InMove("mine", "home-1", "move-a")
	if err != nil || rec.Credential.APIKey != oldKey {
		t.Errorf("after the refusal: key %q, %v; want the old key still in its move", rec.Credential.APIKey, err)
	}
}

func TestAPendingMoveRefusesANewKeyAndTheEditsSentWithIt(t *testing.T) {
	m := keyManager(t)
	startMove(t, m)
	announced := 0
	m.OnCredentialChange(func(string) { announced++ })
	before, _ := m.Record("mine")
	label := "renamed"
	_, err := setKey(m, newKey, func(a *route.Account) { a.Priority = 7 }, &label)
	wantKeyKeptForTheMove(t, m, err)
	if after, _ := m.Record("mine"); !reflect.DeepEqual(after, before) || announced != 0 {
		t.Errorf("the refused change left %+v and announced %d credentials, want %+v and none", after, announced, before)
	}
}

func TestAPendingMoveTakesEditsThatKeepTheKey(t *testing.T) {
	m := keyManager(t)
	startMove(t, m)
	label, off := "renamed", true
	if _, err := m.SetAccount("mine", func(a *route.Account) error { a.Priority = 7; return nil }, &off, &label); err != nil {
		t.Fatal(err)
	}
	if _, err := setKey(m, oldKey, func(a *route.Account) { a.MaxConcurrency = 3 }, nil); err != nil {
		t.Fatalf("an edit that sends the same key again: %v", err)
	}
	rec, err := m.InMove("mine", "home-1", "move-a")
	if err != nil || rec.Credential.APIKey != oldKey || rec.Account.Priority != 7 || rec.Account.MaxConcurrency != 3 || rec.Label != "renamed" || !rec.Disabled {
		t.Errorf("after the edits: %+v, %v; want them all kept and the move still pending", rec, err)
	}
}

func TestAMoveThatStartsWhileTheKeyIsReplacedKeepsTheOldKey(t *testing.T) {
	m := keyManager(t)
	started := false
	_, err := setKey(m, newKey, func(*route.Account) {
		if !started {
			started = true
			startMove(t, m)
		}
	}, nil)
	wantKeyKeptForTheMove(t, m, err)
}

func TestAKeyIsReplacedOnceItsMoveEndsHere(t *testing.T) {
	m := keyManager(t)
	startMove(t, m)
	if err := m.AbortMove("mine", "move-a"); err != nil {
		t.Fatal(err)
	}
	if rec, err := setKey(m, newKey, nil, nil); err != nil || rec.Credential.APIKey != newKey {
		t.Errorf("after the move ended: key %q, %v; want the new key", rec.Credential.APIKey, err)
	}
}
