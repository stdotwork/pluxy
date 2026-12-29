package cred

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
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

func leaseCredential() protocol.Credential {
	return protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: "lease-token", ExpiresAt: time.Now().Add(time.Hour).Unix()}
}

func leaseRecord(id string) Record {
	return Record{ID: id, Extension: provID, Credential: leaseCredential()}
}

func linkedManager(t *testing.T, home string, p *fakeProvider, opts Options) (*Manager, string) {
	t.Helper()
	m, dir := emptyManager(t, p, opts)
	if err := m.SetLeaseHome(home); err != nil {
		t.Fatal(err)
	}
	return m, dir
}

func TestLeasedRecordIsNotRefreshable(t *testing.T) {
	p := &fakeProvider{}
	m, _ := linkedManager(t, "home-1", p, Options{})
	now := time.Now().Truncate(time.Second)
	rec, err := m.PutLeased("home-1", Record{
		ID:        "lease-1",
		Extension: provID,
		Credential: protocol.Credential{
			Kind:        protocol.CredentialOAuth,
			AccessToken: "leased-access-1",
			ExpiresAt:   now.Add(time.Hour).Unix(),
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
	m, _ := linkedManager(t, "home-1", p, Options{})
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
		if c, e := m.StoredCredential(provID, tc.id); c != nil || e == nil {
			t.Errorf("%s: an account check or model list gets the stored token %+v, want an error and no token", tc.id, c)
		}
	}
	if c, e := m.StoredCredential(provID, "fresh"); e != nil || c == nil || c.AccessToken != "leased-token-fresh" {
		t.Errorf("fresh lease, stored credential: %+v, %v", c, e)
	}
	if got := p.refreshCalls(); got != 0 {
		t.Errorf("provider refresh calls = %d, want 0", got)
	}
}

func TestPutLeasedCreateReplaceReopenAndConflicts(t *testing.T) {
	p := &fakeProvider{}
	takenByCfg := false
	m, dir := linkedManager(t, "home-aaa", p, Options{
		Reserved: func(id string) bool { return id == "from-config" },
		Taken:    func(id string) bool { return takenByCfg && id == "taken-id" },
	})

	var changes int
	var credChanges []string
	var removed []string
	m.OnChange(func() { changes++ })
	m.OnCredentialChange(func(id string) { credChanges = append(credChanges, id) })
	m.onRemove = func(id string) { removed = append(removed, id) }

	bad := leaseRecord("bad id!")
	if _, err := m.PutLeased("home-aaa", bad); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid id: err = %v, want ErrInvalid", err)
	}
	badAcct := leaseRecord("bad-acct")
	badAcct.Account = route.Account{MaxConcurrency: -1}
	if _, err := m.PutLeased("home-aaa", badAcct); !errors.Is(err, ErrInvalid) {
		t.Fatalf("bad account: err = %v, want ErrInvalid", err)
	}
	if _, err := m.PutLeased("home-aaa", leaseRecord("from-config")); !errors.Is(err, ErrConflict) {
		t.Fatalf("reserved id: err = %v, want ErrConflict", err)
	}
	takenByCfg = true
	if _, err := m.PutLeased("home-aaa", leaseRecord("taken-id")); !errors.Is(err, ErrConflict) {
		t.Fatalf("taken id: err = %v, want ErrConflict", err)
	}
	takenByCfg = false

	if _, err := m.Create(Record{ID: "LocalAcct", Extension: provID, State: StateActive}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.PutLeased("home-aaa", leaseRecord("localacct")); !errors.Is(err, ErrConflict) {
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

func TestSetLeaseHome(t *testing.T) {
	p := &fakeProvider{}
	var removed []string
	var changes int
	m, _ := emptyManager(t, p, Options{OnRemove: func(id string) { removed = append(removed, id) }})
	m.OnChange(func() { changes++ })

	if err := m.SetLeaseHome("home-a"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Create(Record{ID: "local", Extension: provID, State: StateActive}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.PutLeased("home-a", leaseRecord("a1")); err != nil {
		t.Fatal(err)
	}
	if err := m.SetLeaseHome("home-b"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.PutLeased("home-b", leaseRecord("b1")); err != nil {
		t.Fatal(err)
	}
	if _, err := m.PutLeased("home-a", leaseRecord("a2")); !errors.Is(err, ErrConflict) {
		t.Fatalf("a lease of the previous home: err = %v, want ErrConflict", err)
	}
	removed, changes = nil, 0

	if err := m.SetLeaseHome("home-b"); err != nil {
		t.Fatal(err)
	}
	if len(removed) != 0 || changes != 0 {
		t.Errorf("SetLeaseHome(home-b) again: removed=%v changes=%d, want none", removed, changes)
	}
	if err := m.SetLeaseHome("home-c"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.PutLeased("home-c", leaseRecord("c1")); err != nil {
		t.Fatal(err)
	}
	if _, err := m.PutLeased("home-b", leaseRecord("b2")); !errors.Is(err, ErrConflict) {
		t.Fatalf("b2: err = %v, want ErrConflict", err)
	}
	removed, changes = nil, 0

	if err := m.SetLeaseHome("home-c"); err != nil {
		t.Fatal(err)
	}
	if _, ok := m.Record("c1"); !ok {
		t.Fatal("c1 of the current home was dropped")
	}
	if _, ok := m.Record("b1"); ok {
		t.Fatal("b1 was kept although no longer lent by the current home")
	}
	if _, ok := m.Record("local"); !ok {
		t.Fatal("local record was dropped")
	}
	if _, ok := m.Record("a1"); ok {
		t.Fatal("a1 was kept")
	}

	if err := m.SetLeaseHome(""); err != nil {
		t.Fatal(err)
	}
	if _, ok := m.Record("c1"); ok {
		t.Fatal("c1 was not dropped by SetLeaseHome(\"\")")
	}
	if _, ok := m.Record("local"); !ok {
		t.Fatal("local record was dropped by SetLeaseHome(\"\")")
	}
	if len(removed) != 1 || removed[0] != "c1" || changes != 1 {
		t.Errorf("SetLeaseHome(\"\"): removed=%v changes=%d, want [c1] and 1", removed, changes)
	}
	if _, err := m.PutLeased("home-c", leaseRecord("c2")); !errors.Is(err, ErrConflict) {
		t.Fatalf("a lease after SetLeaseHome(\"\"): err = %v, want ErrConflict", err)
	}
	if _, err := m.PutLeased("", leaseRecord("c3")); !errors.Is(err, ErrConflict) {
		t.Fatalf("a lease of no home: err = %v, want ErrConflict", err)
	}
}

func TestSetLeaseHomeRemovesOnlyOtherHomesLeases(t *testing.T) {
	p := &fakeProvider{}
	var removed []string
	var changes int
	m, dir := emptyManager(t, p, Options{OnRemove: func(id string) { removed = append(removed, id) }})
	if err := m.SetLeaseHome("home-a"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Create(Record{ID: "local", Extension: provID, State: StateActive}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.PutLeased("home-a", leaseRecord("a1")); err != nil {
		t.Fatal(err)
	}
	m.Close()

	reopened, err := Open(FileBackend{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reopened.Create(Record{ID: "b1", Extension: provID, Home: "home-b", State: StateActive, Credential: leaseCredential()}); err != nil {
		t.Fatal(err)
	}
	m2 := NewManager(reopened, single{p}, Options{OnRemove: func(id string) { removed = append(removed, id) }})
	t.Cleanup(m2.Close)
	m2.OnChange(func() { changes++ })

	if err := m2.SetLeaseHome("home-a"); err != nil {
		t.Fatal(err)
	}
	if _, ok := m2.Record("b1"); ok {
		t.Fatal("b1 of another home was kept")
	}
	if _, ok := m2.Record("a1"); !ok {
		t.Fatal("a1 of the current home was dropped")
	}
	if _, ok := m2.Record("local"); !ok {
		t.Fatal("local record was dropped")
	}
	if len(removed) != 1 || removed[0] != "b1" || changes != 1 {
		t.Errorf("removed=%v changes=%d, want [b1] and 1", removed, changes)
	}
}

func TestPutLeasedRefusesAHomeThatIsNotTheCurrentOne(t *testing.T) {
	p := &fakeProvider{}
	m, _ := emptyManager(t, p, Options{})
	if _, err := m.PutLeased("home-a", leaseRecord("early")); !errors.Is(err, ErrConflict) {
		t.Fatalf("before any lease home: err = %v, want ErrConflict", err)
	}
	if err := m.SetLeaseHome("home-a"); err != nil {
		t.Fatal(err)
	}
	for _, home := range []string{"", "home-b"} {
		if _, err := m.PutLeased(home, leaseRecord("other")); !errors.Is(err, ErrConflict) {
			t.Errorf("home %q: err = %v, want ErrConflict", home, err)
		}
	}
	if _, err := m.PutLeased("home-a", leaseRecord("mine")); err != nil {
		t.Fatal(err)
	}
	if err := m.SetLeaseHome(""); err != nil {
		t.Fatal(err)
	}
	if _, err := m.PutLeased("home-a", leaseRecord("late")); !errors.Is(err, ErrConflict) {
		t.Fatalf("after SetLeaseHome(\"\"): err = %v, want ErrConflict", err)
	}
	for _, id := range []string{"early", "other", "mine", "late"} {
		if _, ok := m.Record(id); ok {
			t.Errorf("record %q exists", id)
		}
	}
}

func TestPutLeasedRefusesWhatIsNotALease(t *testing.T) {
	p := &fakeProvider{}
	m, _ := linkedManager(t, "home-a", p, Options{})
	exp := time.Now().Add(time.Hour).Unix()
	for _, tc := range []struct {
		name string
		rec  Record
	}{
		{"no extension", Record{ID: "x", Credential: leaseCredential()}},
		{"refresh token", Record{ID: "x", Extension: provID, Credential: protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: "t", RefreshToken: "r", ExpiresAt: exp}}},
		{"api key with refresh token", Record{ID: "x", Extension: provID, Credential: protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "k", RefreshToken: "r"}}},
		{"oauth without access token", Record{ID: "x", Extension: provID, Credential: protocol.Credential{Kind: protocol.CredentialOAuth, ExpiresAt: exp}}},
		{"api key without key", Record{ID: "x", Extension: provID, Credential: protocol.Credential{Kind: protocol.CredentialAPIKey}}},
		{"no kind", Record{ID: "x", Extension: provID, Credential: protocol.Credential{AccessToken: "t"}}},
		{"refresh_at", Record{ID: "x", Extension: provID, Credential: protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: "t", RefreshAt: exp}}},
	} {
		if _, err := m.PutLeased("home-a", tc.rec); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err = %v, want ErrInvalid", tc.name, err)
		}
		if _, ok := m.Record("x"); ok {
			t.Errorf("%s: a record was stored", tc.name)
		}
	}
	key := Record{ID: "key", Extension: provID, Credential: protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "k"}}
	if _, err := m.PutLeased("home-a", key); err != nil {
		t.Errorf("api key lease: %v", err)
	}
}

func TestLeasedRecordGuards(t *testing.T) {
	p := &fakeProvider{}
	m, _ := linkedManager(t, "home-1", p, Options{})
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
		if !errors.Is(err, ErrConflict) || !strings.Contains(err.Error(), "is your home's; change it on your home") {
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

func TestSetLeasedReplacesTheHomesWholeSet(t *testing.T) {
	m, _ := linkedManager(t, "home-1", &fakeProvider{}, Options{})
	if _, err := m.Create(Record{ID: "own", Extension: provID, State: StateActive}); err != nil {
		t.Fatal(err)
	}
	vertex := Record{ID: "vertex", Extension: provID, Credential: protocol.Credential{Kind: "service_account", AccessToken: "ya29", ExpiresAt: time.Now().Add(time.Hour).Unix()}}
	lease := leaseRecord("a")
	if errs := m.SetLeased("home-1", []Record{lease, leaseRecord("b"), vertex}, nil); len(errs) != 0 {
		t.Fatalf("SetLeased: %v", errs)
	}
	a, _ := m.Record("a")
	if errs := m.SetLeased("home-1", []Record{lease, vertex}, nil); len(errs) != 0 {
		t.Fatalf("SetLeased again: %v", errs)
	}
	if _, ok := m.Record("b"); ok {
		t.Error("an account the home no longer lends stays")
	}
	if again, _ := m.Record("a"); again.Version != a.Version {
		t.Errorf("an unchanged lease was written again: version %d -> %d", a.Version, again.Version)
	}
	if _, ok := m.Record("own"); !ok {
		t.Error("the device's own account went with the home's set")
	}
	errs := m.SetLeased("home-1", []Record{{ID: "c", Extension: provID, Credential: protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: "t", RefreshAt: 5}}}, nil)
	if len(errs) != 1 || !errors.Is(errs[0], ErrInvalid) {
		t.Fatalf("a lease with refresh_at: %v, want one ErrInvalid", errs)
	}
	if errs := m.SetLeased("home-2", nil, nil); len(errs) != 0 {
		t.Fatalf("an empty set from another home: %v", errs)
	}
	if _, ok := m.Record("own"); !ok {
		t.Error("another home's empty set removed the device's own account")
	}
}

func TestSetLeasedKeepsWhatTheHomeCouldNotLeaseYet(t *testing.T) {
	m, _ := linkedManager(t, "home-1", &fakeProvider{}, Options{})
	if errs := m.SetLeased("home-1", []Record{leaseRecord("a"), leaseRecord("b")}, nil); len(errs) != 0 {
		t.Fatal(errs)
	}
	if errs := m.SetLeased("home-1", []Record{leaseRecord("a")}, []string{"b"}); len(errs) != 0 {
		t.Fatal(errs)
	}
	if _, ok := m.Record("b"); !ok {
		t.Error("an account the home said to keep was removed")
	}
}

func TestALeaseUnchangedAcrossADeviceRestartIsNotWrittenAgain(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "credentials")
	open := func() *Manager {
		store, err := Open(FileBackend{Dir: dir})
		if err != nil {
			t.Fatal(err)
		}
		m := NewManager(store, single{&fakeProvider{}}, Options{})
		if err := m.SetLeaseHome("home-1"); err != nil {
			t.Fatal(err)
		}
		return m
	}
	lease := leaseRecord("a")
	lease.Account.Settings = json.RawMessage(`{"base_url":"https://x.example","n":1}`)
	lease.Credential.Data = json.RawMessage(`{"project_id":"p"}`)
	m := open()
	if errs := m.SetLeased("home-1", []Record{lease}, nil); len(errs) != 0 {
		t.Fatal(errs)
	}
	before, _ := m.Record("a")
	m.Close()
	m = open()
	defer m.Close()
	if errs := m.SetLeased("home-1", []Record{lease}, nil); len(errs) != 0 {
		t.Fatal(errs)
	}
	if after, _ := m.Record("a"); after.Version != before.Version {
		t.Errorf("an unchanged lease was written again after a restart: version %d -> %d", before.Version, after.Version)
	}
}

func TestADeviceRemembersItsPauseWhileItsHomeStopsLending(t *testing.T) {
	c := newClashRig(t, Options{})
	work, play := leaseRecord("work"), leaseRecord("play")
	work.Identity = jane
	c.homeLends(t, 0, nil, work, play)
	c.turn(t, "work", true)
	until := c.now.Add(time.Hour)
	if _, _, err := c.m.UpdateAccount("play", nil, nil, &Switch{Off: true, Until: &until}, nil); err != nil {
		t.Fatal(err)
	}
	c.homeLends(t, 0, nil)
	c.has(t, "while neither account is lent", nil)
	c.m.Close()
	c.start(t, Options{})
	c.homeLends(t, 0, nil, work, play)
	c.isOff(t, "after restarting while it was away", "work", true)
	if r, ok := c.m.Record("play"); !ok || !r.Disabled || r.OffUntil == nil || !r.OffUntil.Equal(until) {
		t.Fatalf("play came back off %v until %v, want off until %v", r.Disabled, r.OffUntil, until)
	}
	c.turn(t, "work", false)
	c.homeLends(t, 0, nil)
	c.now = until
	c.homeLends(t, 0, nil, work, play)
	c.isOff(t, "after turning it on", "work", false)
	c.isOff(t, "after the pause ended", "play", false)
}

func TestADevicePauseBelongsToOneAccountOnOneLink(t *testing.T) {
	for _, change := range []string{"identity", "provider", "home", "unlink"} {
		t.Run(change, func(t *testing.T) {
			c := newClashRig(t, Options{})
			work := leaseRecord("work")
			work.Identity = jane
			c.homeLends(t, 0, nil, work)
			c.turn(t, "work", true)
			c.homeLends(t, 0, nil)
			switch change {
			case "identity":
				work.Identity = joe
			case "provider":
				work.Extension = "test/other"
			case "home":
				if err := c.m.SetLeaseHome("home-2"); err != nil {
					t.Fatal(err)
				}
			case "unlink":
				if err := c.m.SetLeaseHome(""); err != nil {
					t.Fatal(err)
				}
			}
			if err := c.m.SetLeaseHome("home-1"); err != nil {
				t.Fatal(err)
			}
			c.homeLends(t, 0, nil, work)
			c.isOff(t, "after a change of "+change, "work", false)
			if change == "identity" {
				work.Identity = jane
				c.homeLends(t, 0, nil, work)
				c.isOff(t, "after the original account returns", "work", true)
			}
		})
	}
}

func TestPausesFollowTheirAccountsWhenAnotherUsesTheSameID(t *testing.T) {
	c := newClashRig(t, Options{})
	first, second := leaseRecord("work"), leaseRecord("work")
	first.Identity, second.Identity = jane, joe
	c.homeLends(t, 0, nil, first)
	c.turn(t, "work", true)
	c.homeLends(t, 0, nil)
	c.homeLends(t, 0, nil, second)
	until := c.now.Add(time.Hour)
	if _, _, err := c.m.UpdateAccount("work", nil, nil, &Switch{Off: true, Until: &until}, nil); err != nil {
		t.Fatal(err)
	}
	c.homeLends(t, 0, nil, first)
	if r, ok := c.m.Record("work"); !ok || !r.Disabled || r.OffUntil != nil {
		t.Fatalf("the first account came back off %v until %v, want off indefinitely", r.Disabled, r.OffUntil)
	}
	other := leaseRecord("work")
	other.Extension = "test/other"
	c.homeLends(t, 0, nil, other)
	c.isOff(t, "on another provider", "work", false)
	c.m.Close()
	c.start(t, Options{})
	c.homeLends(t, 0, nil, second)
	if r, ok := c.m.Record("work"); !ok || !r.Disabled || r.OffUntil == nil || !r.OffUntil.Equal(until) {
		t.Fatalf("the second account came back off %v until %v, want off until %v", r.Disabled, r.OffUntil, until)
	}
	c.homeLends(t, 0, nil)
	c.now = until
	c.homeLends(t, 0, nil, first)
	c.isOff(t, "at the second account's deadline", "work", true)
}

func TestADeviceDropsTheLeaseAndRetriesSavingItsPause(t *testing.T) {
	c := newClashRig(t, Options{})
	work := leaseRecord("work")
	c.homeLends(t, 0, nil, work)
	c.turn(t, "work", true)
	path := filepath.Join(c.dir, pauseFile("home-1"))
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	errs := c.m.SetLeased("home-1", nil, nil)
	var unsaved *UnsavedError
	if len(errs) != 1 || !errors.As(errs[0], &unsaved) {
		t.Errorf("withdrawing the account returned %v, want the unsaved pause", errs)
	}
	c.has(t, "while the pause cannot be saved", nil)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	c.homeLends(t, 0, nil)
	c.m.Close()
	c.start(t, Options{})
	c.homeLends(t, 0, nil, work)
	c.isOff(t, "after storage recovered and the device restarted", "work", true)
}

func TestADeviceWaitsForItsPausesBeforeTakingANewLease(t *testing.T) {
	t.Run("next lease", func(t *testing.T) { checkPauseRecovery(t, false) })
	t.Run("shutdown", func(t *testing.T) { checkPauseRecovery(t, true) })
}

func checkPauseRecovery(t *testing.T, restart bool) {
	c := newClashRig(t, Options{})
	work, play, away := leaseRecord("work"), leaseRecord("play"), leaseRecord("away")
	c.homeLends(t, 0, nil, work, play, away)
	c.turn(t, "work", true)
	c.turn(t, "away", true)
	c.homeLends(t, 0, nil, play, away)
	c.m.Close()
	path := filepath.Join(c.dir, pauseFile("home-1"))
	saved := path + ".saved"
	if err := os.Rename(path, saved); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := Open(FileBackend{Dir: c.dir})
	if err != nil {
		t.Fatal(err)
	}
	c.m = NewManager(store, single{&fakeProvider{}}, Options{})
	t.Cleanup(c.m.Close)
	if err := c.m.SetLeaseHome("home-1"); err == nil || !strings.Contains(err.Error(), "restore") {
		t.Fatalf("unreadable pauses: %v, want a recovery instruction", err)
	}
	if errs := c.m.SetLeased("home-1", []Record{work, play}, nil); len(errs) == 0 {
		t.Fatal("the device did not report its unreadable pauses")
	}
	c.has(t, "until pauses can be read", map[string]string{"play": play.Credential.AccessToken})
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(saved, path); err != nil {
		t.Fatal(err)
	}
	if restart {
		c.m.Close()
		c.start(t, Options{})
	}
	c.homeLends(t, 0, nil, work, play, away)
	c.isOff(t, "withdrawn while the pause file was unreadable", "away", true)
	c.isOff(t, "after the pause file returned", "work", true)
	c.isOff(t, "after the pause file returned", "play", false)
}

func TestLeavingAHomeRetiresItsLeasesEvenWhenDeletionFails(t *testing.T) {
	for _, next := range []string{"home-b", ""} {
		t.Run("to-"+next, func(t *testing.T) {
			b := FileBackend{Dir: filepath.Join(t.TempDir(), "credentials")}
			m := managerIn(t, stopsBeforeDelete{b})
			if err := m.SetLeaseHome("home-a"); err != nil {
				t.Fatal(err)
			}
			if _, err := m.Create(ownSignIn("local", "refresh-local")); err != nil {
				t.Fatal(err)
			}
			if _, err := m.PutLeased("home-a", leaseRecord("work")); err != nil {
				t.Fatal(err)
			}
			if err := m.SetLeaseHome(next); err == nil {
				t.Fatal("the failed delete was not reported")
			}
			check := func(m *Manager) {
				t.Helper()
				if got := m.Records(); len(got) != 1 || got[0].ID != "local" {
					t.Error("the device should list only its local account")
				}
				if _, _, err := m.Credential(t.Context(), provID, "work"); err == nil {
					t.Error("the device still serves the old home's account")
				}
			}
			check(m)
			m.Close()
			m = managerIn(t, stopsBeforeDelete{b})
			if err := m.SetLeaseHome(next); err == nil {
				t.Fatal("the delete still fails at startup")
			}
			check(m)
			m.Close()
			m = managerIn(t, b)
			if err := m.SetLeaseHome(next); err != nil {
				t.Fatal(err)
			}
			check(m)
			if _, err := os.Stat(filepath.Join(b.Dir, "work.json")); !os.IsNotExist(err) {
				t.Fatalf("after recovery: %v, want the old lease gone", err)
			}
		})
	}
}

func TestADeviceRetriesRemovingOldLeasesWithoutDeletingReplacements(t *testing.T) {
	for _, retry := range []string{"lease update", "shutdown", "local", "other home", "replaced file"} {
		t.Run(retry, func(t *testing.T) {
			b := FileBackend{Dir: filepath.Join(t.TempDir(), "credentials")}
			m := managerIn(t, deleteFailsOnce{FileBackend: b, failed: new(bool)})
			if err := m.SetLeaseHome("home-a"); err != nil {
				t.Fatal(err)
			}
			old, err := m.PutLeased("home-a", leaseRecord("work"))
			if err != nil {
				t.Fatal(err)
			}
			if err := m.SetLeaseHome("home-b"); err == nil {
				t.Fatal("the failed delete was not reported")
			}
			var replacement Record
			switch retry {
			case "lease update":
				if errs := m.SetLeased("home-b", nil, nil); len(errs) != 0 {
					t.Fatal(errs)
				}
				if _, err := os.Stat(filepath.Join(b.Dir, "work.json")); !os.IsNotExist(err) {
					t.Fatalf("after receiving leases: %v, want the old lease gone", err)
				}
			case "local":
				replacement, err = m.Create(ownSignIn("Work", "refresh-new"))
			case "other home":
				replacement, err = m.PutLeased("home-b", leaseRecord("work"))
			case "replaced file":
				replacement = ownSignIn("work", "refresh-new")
				replacement.Registration = newRegistration()
				err = b.Save(replacement)
			}
			if err != nil {
				t.Fatal(err)
			}
			m.Close()
			m = managerIn(t, b)
			if replacement.ID == "" {
				if len(m.Records()) != 0 {
					t.Fatal("old lease remained on disk")
				}
			} else if r, ok := m.Record(replacement.ID); !ok || r.Registration == old.Registration || r.Registration != replacement.Registration {
				t.Fatal("the new account did not survive the retry")
			}
		})
	}
}

func TestADeviceKeepsLeasesAndPausesOnlyForTheSameLink(t *testing.T) {
	for _, link := range []string{"", "first-link"} {
		t.Run("from-"+link, func(t *testing.T) {
			b := FileBackend{Dir: filepath.Join(t.TempDir(), "credentials")}
			open := func(link string) *Manager {
				m := managerIn(t, b)
				if err := m.SetLeaseLink("home", link); err != nil {
					t.Fatal(err)
				}
				return m
			}
			m := open(link)
			work, play := leaseRecord("work"), leaseRecord("play")
			if errs := m.SetLeased("home", []Record{work, play}, nil); len(errs) != 0 {
				t.Fatal(errs)
			}
			if _, err := m.SetDisabled("play", true); err != nil {
				t.Fatal(err)
			}
			if errs := m.SetLeased("home", []Record{work}, nil); len(errs) != 0 {
				t.Fatal(errs)
			}
			if _, err := m.Create(ownSignIn("moved", "refresh-moved")); err != nil {
				t.Fatal(err)
			}
			if _, err := m.StartMove("moved", "home", "move"); err != nil {
				t.Fatal(err)
			}
			if _, err := m.HandOver("moved", "move", "moved", &work.Credential); err != nil {
				t.Fatal(err)
			}
			m.Close()
			m = open(link)
			for _, id := range []string{"work", "moved"} {
				if r, ok := m.Record(id); !ok || r.Home != "home" || !m.Serves(r) {
					t.Errorf("%q was lost across a restart", id)
				}
			}
			if r, err := m.PutLeased("home", play); err != nil || !r.Disabled {
				t.Fatalf("restored account off=%t, err=%v", r.Disabled, err)
			}
			if errs := m.SetLeased("home", []Record{work}, []string{"moved"}); len(errs) != 0 {
				t.Fatal(errs)
			}
			m.Close()
			m = open("new-link")
			if len(m.Records()) != 0 {
				t.Error("an old lease returned on the new link")
			}
			if r, err := m.PutLeased("home", play); err != nil || r.Disabled {
				t.Fatalf("account on the new link off=%t, err=%v", r.Disabled, err)
			}
		})
	}
}

type blockedPauseCleanup struct {
	FileBackend
	err error
}

func (b *blockedPauseCleanup) KeepLeasePauses(scope string) error {
	if b.err != nil {
		return b.err
	}
	return b.FileBackend.KeepLeasePauses(scope)
}

func TestADeviceKeepsItsPauseWhileRetryingOldLinkCleanup(t *testing.T) {
	for _, tc := range []struct {
		name, link string
		restart    bool
	}{
		{"next lease update", "second", false},
		{"restart on a legacy link", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := &blockedPauseCleanup{FileBackend: FileBackend{Dir: filepath.Join(t.TempDir(), "credentials")}}
			c := clashRig{m: managerIn(t, b), now: time.Now()}
			if err := c.m.SetLeaseLink("home-1", "first"); err != nil {
				t.Fatal(err)
			}
			work := leaseRecord("work")
			c.homeLends(t, 0, nil, work)
			c.turn(t, "work", true)
			c.homeLends(t, 0, nil)

			b.err = errors.New("cannot remove old pauses")
			if err := c.m.SetLeaseLink("home-1", tc.link); !errors.Is(err, b.err) {
				t.Fatalf("switching links: %v, want cleanup error", err)
			}
			if r, err := c.m.PutLeased("home-1", work); err != nil || r.Disabled {
				t.Fatalf("fresh link: off=%v, err=%v", r.Disabled, err)
			}
			c.turn(t, "work", true)
			if err := errors.Join(c.m.SetLeased("home-1", nil, nil)...); !errors.Is(err, b.err) {
				t.Fatalf("withdrawing account: %v, want cleanup error", err)
			}
			c.has(t, "after withdrawal", nil)
			if tc.restart {
				c.m.Close()
				c.m = managerIn(t, b)
				if err := c.m.SetLeaseLink("home-1", tc.link); !errors.Is(err, b.err) {
					t.Fatalf("reopening: %v, want cleanup error", err)
				}
			} else if saved, err := b.LoadLeasePauses(tc.link); err != nil || len(saved) != 1 {
				t.Errorf("before cleanup: saved %d pauses, err=%v, want one", len(saved), err)
			}
			b.err = nil
			c.homeLends(t, 0, nil)
			if _, err := os.Stat(filepath.Join(b.Dir, pauseFile("first"))); !os.IsNotExist(err) {
				t.Errorf("old file after recovery: %v, want absent", err)
			}
			c.m.Close()
			c.m = managerIn(t, b)
			if err := c.m.SetLeaseLink("home-1", tc.link); err != nil {
				t.Fatal(err)
			}
			c.homeLends(t, 0, nil, work)
			c.isOff(t, "after cleanup and restart", "work", true)
		})
	}
}
