package cred

import (
	"bytes"
	"context"
	"errors"
	"log"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/internal/route"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

func emptyManager(t *testing.T, p *fakeProvider, opts Options) (*Manager, string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "credentials")
	store, err := Open(FileBackend{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	m := NewManager(store, single{p}, opts)
	t.Cleanup(m.Close)
	return m, dir
}

func TestLeasedRecordIsNotRefreshable(t *testing.T) {
	p := &fakeProvider{}
	m, _ := emptyManager(t, p, Options{})
	now := time.Now().Truncate(time.Second)
	rec, err := m.PutLeased("home-1", Record{
		ID:        "lease-1",
		Extension: provID,
		Credential: protocol.Credential{
			Kind:         protocol.CredentialOAuth,
			AccessToken:  "leased-access-1",
			RefreshToken: "should-not-refresh",
			ExpiresAt:    now.Add(time.Hour).Unix(),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if m.Refreshable(rec) {
		t.Fatal("Refreshable returned true for a leased record")
	}
	if _, err := m.Refresh(context.Background(), "lease-1"); !errors.Is(err, ErrConflict) {
		t.Fatalf("Refresh err = %v, want ErrConflict", err)
	}
	if m.Rejected(context.Background(), "lease-1", rec.Version) {
		t.Fatal("Rejected returned true for a leased record")
	}
	if got := p.refreshCalls(); got != 0 {
		t.Fatalf("provider refresh calls = %d, want 0", got)
	}
}

func TestLeasedCredentialExpiryLead(t *testing.T) {
	p := &fakeProvider{}
	m, _ := emptyManager(t, p, Options{})
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	m.now = func() time.Time { return now }

	put := func(id string, exp int64) {
		t.Helper()
		_, err := m.PutLeased("home-1", Record{
			ID:        id,
			Extension: provID,
			Credential: protocol.Credential{
				Kind:        protocol.CredentialOAuth,
				AccessToken: "leased-token-" + id,
				ExpiresAt:   exp,
			},
		})
		if err != nil {
			t.Fatal(err)
		}
	}

	put("fresh", now.Add(2*time.Minute+time.Second).Unix())
	c, v, e := m.Credential(context.Background(), provID, "fresh")
	if e != nil || c == nil || c.AccessToken != "leased-token-fresh" || v != 1 {
		t.Fatalf("fresh lease: cred=%+v ver=%d err=%v", c, v, e)
	}

	put("no-expiry", 0)
	c, _, e = m.Credential(context.Background(), provID, "no-expiry")
	if e != nil || c == nil || c.AccessToken != "leased-token-no-expiry" {
		t.Fatalf("lease without expiry: cred=%+v err=%v", c, e)
	}

	for _, tc := range []struct {
		id  string
		exp int64
	}{
		{"at-boundary", now.Add(2 * time.Minute).Unix()},
		{"soon", now.Add(30 * time.Second).Unix()},
		{"expired", now.Add(-time.Minute).Unix()},
	} {
		put(tc.id, tc.exp)
		c, v, e := m.Credential(context.Background(), provID, tc.id)
		if c != nil || v != 0 || e == nil {
			t.Fatalf("%s: got cred=%+v ver=%d err=%v, want error and no token", tc.id, c, v, e)
		}
		if e.Code != llm.CodeUnavailable || e.Scope != llm.ScopeCredential || !e.Retryable {
			t.Errorf("%s: err=%+v, want unavailable/credential/retryable", tc.id, e)
		}
		if !strings.Contains(e.Message, "home") || strings.Contains(e.Message, "leased-token-") {
			t.Errorf("%s: unexpected message %q", tc.id, e.Message)
		}
	}
	if got := p.refreshCalls(); got != 0 {
		t.Errorf("provider refresh calls = %d, want 0", got)
	}
}

func TestPutLeasedCreateReplaceReopenAndConflicts(t *testing.T) {
	p := &fakeProvider{}
	takenByCfg := false
	m, dir := emptyManager(t, p, Options{
		Reserved: func(id string) bool { return id == "from-config" },
		Taken:    func(id string) bool { return takenByCfg && id == "taken-id" },
	})

	var changes int
	var credChanges []string
	var removed []string
	m.OnChange(func() { changes++ })
	m.OnCredentialChange(func(id string) { credChanges = append(credChanges, id) })
	m.onRemove = func(id string) { removed = append(removed, id) }

	if _, err := m.PutLeased("", Record{ID: "a", Extension: provID}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("empty home: err = %v, want ErrInvalid", err)
	}
	if _, err := m.PutLeased("home-1", Record{ID: "bad id!", Extension: provID}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid id: err = %v, want ErrInvalid", err)
	}
	if _, err := m.PutLeased("home-1", Record{ID: "bad-acct", Extension: provID, Account: route.Account{MaxConcurrency: -1}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("bad account: err = %v, want ErrInvalid", err)
	}
	if _, err := m.PutLeased("home-1", Record{ID: "from-config", Extension: provID}); !errors.Is(err, ErrConflict) {
		t.Fatalf("reserved id: err = %v, want ErrConflict", err)
	}
	takenByCfg = true
	if _, err := m.PutLeased("home-1", Record{ID: "taken-id", Extension: provID}); !errors.Is(err, ErrConflict) {
		t.Fatalf("taken id: err = %v, want ErrConflict", err)
	}
	takenByCfg = false

	if _, err := m.Create(Record{ID: "LocalAcct", Extension: provID, State: StateActive}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.PutLeased("home-1", Record{ID: "localacct", Extension: provID}); !errors.Is(err, ErrConflict) {
		t.Fatalf("case-insensitive local conflict: err = %v, want ErrConflict", err)
	}

	changes = 0
	m.mu.Lock()
	m.renewals["shared"] = &renewal{err: &llm.Error{Code: llm.CodeUnavailable, Message: "old"}}
	m.mu.Unlock()

	var logBuf bytes.Buffer
	origOut := log.Writer()
	log.SetOutput(&logBuf)
	t.Cleanup(func() { log.SetOutput(origOut) })

	created, err := m.PutLeased("home-aaa", Record{
		ID:            "shared",
		Extension:     provID,
		State:         StateReauth,
		Reason:        "stale",
		Label:         "Work",
		ProviderLabel: "work@example.test",
		Identity:      map[string]string{"email": "work@example.test"},
		Account:       route.Account{Priority: 2},
		Credential: protocol.Credential{
			Kind:        protocol.CredentialOAuth,
			AccessToken: "secret-lease-token-1",
			ExpiresAt:   time.Now().Add(time.Hour).Unix(),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if created.Home != "home-aaa" || created.State != StateActive || created.Reason != "" || created.Version != 1 {
		t.Fatalf("created = %+v", created)
	}
	if changes != 1 || len(credChanges) != 0 {
		t.Fatalf("after create: changes=%d credChanges=%v, want 1 and empty", changes, credChanges)
	}
	m.mu.Lock()
	_, hasRenewal := m.renewals["shared"]
	m.mu.Unlock()
	if hasRenewal {
		t.Fatal("renewals entry was not cleared on create")
	}
	if gotLog := logBuf.String(); !strings.Contains(gotLog, "home-aaa") || !strings.Contains(gotLog, "shared") || strings.Contains(gotLog, "secret-lease-token-1") {
		t.Errorf("log = %q, want account name and home without token", gotLog)
	}

	if _, err := m.SetDisabled("shared", true); err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	m.renewals["shared"] = &renewal{err: &llm.Error{Code: llm.CodeUnavailable, Message: "old"}}
	m.mu.Unlock()
	logBuf.Reset()

	updated, err := m.PutLeased("home-aaa", Record{
		ID:            "shared",
		Extension:     provID,
		Disabled:      false,
		Label:         "Work 2",
		ProviderLabel: "work2@example.test",
		Identity:      map[string]string{"email": "work2@example.test"},
		Account:       route.Account{Priority: 5},
		Credential: protocol.Credential{
			Kind:        protocol.CredentialOAuth,
			AccessToken: "secret-lease-token-2",
			ExpiresAt:   time.Now().Add(2 * time.Hour).Unix(),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if updated.Registration != created.Registration || updated.Version != created.Version+2 {
		t.Errorf("reg=%q (was %q) ver=%d (was %d + SetDisabled)", updated.Registration, created.Registration, updated.Version, created.Version)
	}
	if !updated.Disabled || updated.State != StateActive || updated.Reason != "" || updated.Home != "home-aaa" {
		t.Errorf("updated state: disabled=%v state=%q reason=%q home=%q", updated.Disabled, updated.State, updated.Reason, updated.Home)
	}
	if updated.Label != "Work 2" || updated.ProviderLabel != "work2@example.test" || updated.Identity["email"] != "work2@example.test" || updated.Account.Priority != 5 {
		t.Errorf("updated fields: %+v", updated)
	}
	if updated.Credential.AccessToken != "secret-lease-token-2" {
		t.Errorf("updated token = %q", updated.Credential.AccessToken)
	}
	if len(credChanges) != 1 || credChanges[0] != "shared" {
		t.Errorf("credChanges = %v, want [shared]", credChanges)
	}
	if gotLog := logBuf.String(); !strings.Contains(gotLog, "home-aaa") || strings.Contains(gotLog, "secret-lease-token-2") {
		t.Errorf("replace log = %q, want home without token", gotLog)
	}

	recreated, err := m.PutLeased("home-aaa", Record{
		ID:        "shared",
		Extension: "test/other",
		Credential: protocol.Credential{
			Kind:        protocol.CredentialOAuth,
			AccessToken: "secret-lease-token-3",
			ExpiresAt:   time.Now().Add(time.Hour).Unix(),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if recreated.Extension != "test/other" || recreated.Disabled || recreated.Registration == updated.Registration {
		t.Errorf("an account of another extension under the same ID is a new account, not turned off: ext=%q disabled=%v reg=%q (old %q)", recreated.Extension, recreated.Disabled, recreated.Registration, updated.Registration)
	}
	if len(removed) != 1 || removed[0] != "shared" {
		t.Errorf("removed = %v, want [shared]", removed)
	}

	m.Close()
	reopened, err := Open(FileBackend{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reopened.Close() })
	persisted, ok := reopened.Get("shared")
	if !ok || persisted.Home != "home-aaa" || persisted.Disabled || persisted.Extension != "test/other" {
		t.Fatalf("after reopen: ok=%v rec=%+v", ok, persisted)
	}
}

func TestDropLeased(t *testing.T) {
	p := &fakeProvider{}
	var removed []string
	var changes int
	m, _ := emptyManager(t, p, Options{OnRemove: func(id string) { removed = append(removed, id) }})
	m.OnChange(func() { changes++ })

	if _, err := m.Create(Record{ID: "local", Extension: provID, State: StateActive}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.PutLeased("home-a", Record{ID: "a1", Extension: provID}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.PutLeased("home-b", Record{ID: "b1", Extension: provID}); err != nil {
		t.Fatal(err)
	}
	removed, changes = nil, 0

	if err := m.DropLeased("home-a"); err != nil {
		t.Fatal(err)
	}
	if _, ok := m.Record("b1"); ok {
		t.Fatal("b1 was not dropped")
	}
	if _, ok := m.Record("a1"); !ok {
		t.Fatal("a1 from kept home was dropped")
	}
	if _, ok := m.Record("local"); !ok {
		t.Fatal("local record was dropped")
	}
	if len(removed) != 1 || removed[0] != "b1" || changes != 1 {
		t.Errorf("DropLeased(home-a): removed=%v changes=%d, want [b1] and 1", removed, changes)
	}

	if err := m.DropLeased(""); err != nil {
		t.Fatal(err)
	}
	if _, ok := m.Record("a1"); ok {
		t.Fatal("a1 was not dropped by DropLeased(\"\")")
	}
	if _, ok := m.Record("local"); !ok {
		t.Fatal("local record was dropped by DropLeased(\"\")")
	}
	if len(removed) != 2 || removed[1] != "a1" || changes != 2 {
		t.Errorf("DropLeased(\"\"): removed=%v changes=%d", removed, changes)
	}
}

func TestLeasedRecordGuards(t *testing.T) {
	p := &fakeProvider{}
	m, _ := emptyManager(t, p, Options{})
	if _, err := m.PutLeased("home-1", Record{
		ID:        "shared",
		Extension: provID,
		Credential: protocol.Credential{
			Kind:        protocol.CredentialOAuth,
			AccessToken: "tok",
			ExpiresAt:   time.Now().Add(time.Hour).Unix(),
		},
	}); err != nil {
		t.Fatal(err)
	}

	wantConflict := func(name string, err error) {
		t.Helper()
		if !errors.Is(err, ErrConflict) || !strings.Contains(err.Error(), "is your home's; change it on the home") {
			t.Errorf("%s: err = %v, want ErrConflict naming the home", name, err)
		}
	}

	_, err := m.StartLogin(context.Background(), LoginRequest{
		Account:   route.Account{ID: "shared"},
		Extension: provID,
		Method:    "device",
		Reauth:    true,
	})
	wantConflict("StartLogin reauth", err)

	_, err = m.Adopt("shared", protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: "new"})
	wantConflict("Adopt enabled", err)

	disabled := true
	if rec, err := m.SetAccount("shared", nil, &disabled, nil); err != nil || !rec.Disabled {
		t.Fatalf("SetAccount(disabled=true): rec=%+v err=%v", rec, err)
	}

	_, err = m.Adopt("shared", protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: "new"})
	wantConflict("Adopt disabled", err)

	label := "renamed"
	_, err = m.SetAccount("shared", nil, nil, &label)
	wantConflict("SetAccount label", err)

	_, err = m.SetAccount("shared", nil, &disabled, &label)
	wantConflict("SetAccount disabled+label", err)

	_, err = m.SetAccount("shared", func(a *route.Account) error { a.Priority = 3; return nil }, nil, nil)
	wantConflict("SetAccount change", err)

	_, err = m.SetAccount("shared", func(a *route.Account) error { a.Priority = 3; return nil }, &disabled, nil)
	wantConflict("SetAccount disabled+change", err)

	_, err = m.SetAccount("shared", nil, nil, nil)
	wantConflict("SetAccount empty", err)

	wantConflict("Remove", m.Remove("shared"))

	if _, ok := m.Record("shared"); !ok {
		t.Fatal("leased record disappeared after refused operations")
	}
}
