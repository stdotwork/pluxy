package cred

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

func leasedManager(t *testing.T, p *fakeProvider, c protocol.Credential) *Manager {
	t.Helper()
	store, err := Open(FileBackend{Dir: filepath.Join(t.TempDir(), "credentials")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Create(Record{ID: "acct", Extension: provID, State: StateActive, Credential: c}); err != nil {
		t.Fatal(err)
	}
	m := NewManager(store, single{p}, Options{})
	t.Cleanup(m.Close)
	return m
}

func signIn(expiresIn time.Duration) protocol.Credential {
	return protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: "access-0", RefreshToken: "refresh-0",
		ExpiresAt: time.Now().Add(expiresIn).Unix()}
}

func TestLeasedRenewalPoint(t *testing.T) {
	for _, c := range []struct {
		name               string
		life               time.Duration
		unleased, isLeased time.Duration
	}{
		{"a long token renews 15 minutes before it expires", 2 * time.Hour, 2*time.Hour - 5*time.Minute, 2*time.Hour - 15*time.Minute},
		{"a 20 minute token renews half way", 20 * time.Minute, 15 * time.Minute, 10 * time.Minute},
		{"never later than the extension asks", 8 * time.Minute, 3 * time.Minute, 3 * time.Minute},
	} {
		t.Run(c.name, func(t *testing.T) {
			m := leasedManager(t, &fakeProvider{}, signIn(c.life))
			rec, _ := m.Record("acct")
			exp := rec.Credential.ExpiresAt
			issued := rec.UpdatedAt
			near := func(got int64, want time.Duration) bool {
				d := time.Unix(got, 0).Sub(issued.Add(want))
				return d > -2*time.Second && d < 2*time.Second
			}
			if got := m.renewAtFor(rec); !near(got, c.unleased) {
				t.Errorf("not leased: renews at %s, want about %s after the sign-in (expires %s)", time.Unix(got, 0), c.unleased, time.Unix(exp, 0))
			}
			m.SetLeased("acct", true)
			if got := m.renewAtFor(rec); !near(got, c.isLeased) {
				t.Errorf("leased: renews at %s, want about %s after the sign-in (expires %s)", time.Unix(got, 0), c.isLeased, time.Unix(exp, 0))
			}
		})
	}
}

func TestLeasedRenewsWithoutRequests(t *testing.T) {
	c := signIn(time.Hour)
	c.RefreshAt = time.Now().Add(time.Second).Unix()

	p := &fakeProvider{}
	m := leasedManager(t, p, c)
	time.Sleep(2500 * time.Millisecond)
	if n := p.refreshCalls(); n != 0 {
		t.Fatalf("an account not leased was renewed %d times with no request", n)
	}
	if m.leaseWake != nil {
		t.Fatal("the background renewal runs though no account is leased")
	}

	p = &fakeProvider{}
	m = leasedManager(t, p, c)
	m.SetLeased("acct", true)
	deadline := time.Now().Add(5 * time.Second)
	for p.refreshCalls() == 0 && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	if n := p.refreshCalls(); n != 1 {
		t.Fatalf("refresh calls = %d, want 1", n)
	}
	rec, _ := m.Record("acct")
	if rec.Credential.AccessToken != "access-1" {
		t.Errorf("access token = %q, want the renewed one", rec.Credential.AccessToken)
	}
	time.Sleep(1500 * time.Millisecond)
	if n := p.refreshCalls(); n != 1 {
		t.Errorf("refresh calls = %d after the renewal, want 1: the renewed credential is good for an hour", n)
	}
}

func TestLeasedRenewalBacksOffAfterAFailure(t *testing.T) {
	c := signIn(time.Hour)
	c.RefreshAt = time.Now().Unix()
	p := &fakeProvider{fail: &llm.Error{Code: llm.CodeUnavailable, Scope: llm.ScopeEndpoint, Retryable: true, Message: "down"}}
	m := leasedManager(t, p, c)
	m.SetLeased("acct", true)
	deadline := time.Now().Add(5 * time.Second)
	for p.refreshCalls() == 0 && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	time.Sleep(2 * time.Second)
	if n := p.refreshCalls(); n != 1 {
		t.Errorf("refresh calls = %d, want 1: a failed renewal waits before the next", n)
	}
}

func TestLeasedStopsWhenNoLongerLeased(t *testing.T) {
	c := signIn(time.Hour)
	c.RefreshAt = time.Now().Add(1500 * time.Millisecond).Unix()
	p := &fakeProvider{}
	m := leasedManager(t, p, c)
	m.SetLeased("acct", true)
	m.SetLeased("acct", false)
	if m.Leased("acct") {
		t.Fatal("still leased")
	}
	time.Sleep(3 * time.Second)
	if n := p.refreshCalls(); n != 0 {
		t.Errorf("refresh calls = %d, want 0 once the account is no longer leased", n)
	}
}

func TestLeasedAccountAddedLater(t *testing.T) {
	store, err := Open(FileBackend{Dir: filepath.Join(t.TempDir(), "credentials")})
	if err != nil {
		t.Fatal(err)
	}
	p := &fakeProvider{}
	m := NewManager(store, single{p}, Options{})
	t.Cleanup(m.Close)
	m.SetLeased("late", true)
	time.Sleep(200 * time.Millisecond)
	c := signIn(time.Hour)
	c.RefreshAt = time.Now().Add(time.Second).Unix()
	if _, err := m.Create(Record{ID: "late", Extension: provID, State: StateActive, Credential: c}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for p.refreshCalls() == 0 && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	if n := p.refreshCalls(); n != 1 {
		t.Errorf("refresh calls = %d, want 1 for an account signed in after it was marked leased", n)
	}
}

func TestLeasedRenewalCountsFromWhenTheTokenWasIssued(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "credentials")
	store, err := Open(FileBackend{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	issued := time.Now().Truncate(time.Second)
	store.now = func() time.Time { return issued }
	c := signIn(0)
	c.ExpiresAt = issued.Add(20 * time.Minute).Unix()
	if _, err := store.Create(Record{ID: "acct", Extension: provID, State: StateActive, Credential: c}); err != nil {
		t.Fatal(err)
	}
	store.now = func() time.Time { return issued.Add(12 * time.Minute) }
	m := NewManager(store, single{&fakeProvider{}}, Options{})
	t.Cleanup(m.Close)
	label := "renamed"
	rec, err := m.SetAccount("acct", nil, nil, &label)
	if err != nil {
		t.Fatal(err)
	}
	m.SetLeased("acct", true)
	if got, want := m.renewAtFor(rec), issued.Add(10*time.Minute).Unix(); got != want {
		t.Errorf("after a label edit 12 minutes in, renews %ds after the sign-in, want %ds: half way through the token's life",
			got-issued.Unix(), want-issued.Unix())
	}

	m.Close()
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(FileBackend{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reopened.Close() })
	m = NewManager(reopened, single{&fakeProvider{}}, Options{})
	t.Cleanup(m.Close)
	m.SetLeased("acct", true)
	rec, _ = m.Record("acct")
	if got, want := m.renewAtFor(rec), issued.Add(10*time.Minute).Unix(); got != want {
		t.Errorf("after a restart, renews %ds after the sign-in, want %ds", got-issued.Unix(), want-issued.Unix())
	}

	reopened.now = func() time.Time { return issued.Add(14 * time.Minute) }
	c.AccessToken, c.ExpiresAt = "access-1", issued.Add(34*time.Minute).Unix()
	if rec, err = reopened.Update("acct", rec.Registration, rec.Version, func(r *Record) { r.Credential = c }); err != nil {
		t.Fatal(err)
	}
	if got, want := m.renewAtFor(rec), issued.Add(24*time.Minute).Unix(); got != want {
		t.Errorf("a token issued 14 minutes in renews %ds after the first sign-in, want %ds", got-issued.Unix(), want-issued.Unix())
	}
}

func TestLeasedRenewalOfARecordWithoutIssueTimeCountsFromItsLastUpdate(t *testing.T) {
	store, err := Open(FileBackend{Dir: filepath.Join(t.TempDir(), "credentials")})
	if err != nil {
		t.Fatal(err)
	}
	issued := time.Now().Truncate(time.Second)
	store.now = func() time.Time { return issued }
	c := signIn(0)
	c.ExpiresAt = issued.Add(20 * time.Minute).Unix()
	if _, err := store.Create(Record{ID: "acct", Extension: provID, State: StateActive, Credential: c}); err != nil {
		t.Fatal(err)
	}
	old := store.recs["acct"]
	old.IssuedAt = time.Time{}
	store.recs["acct"] = old
	store.now = func() time.Time { return issued.Add(12 * time.Minute) }
	m := NewManager(store, single{&fakeProvider{}}, Options{})
	t.Cleanup(m.Close)
	label := "renamed"
	rec, err := m.SetAccount("acct", nil, nil, &label)
	if err != nil {
		t.Fatal(err)
	}
	m.SetLeased("acct", true)
	if got, want := m.renewAtFor(rec), issued.Add(10*time.Minute).Unix(); got != want {
		t.Errorf("a record saved before issue times, edited 12 minutes in, renews %ds after the sign-in, want %ds",
			got-issued.Unix(), want-issued.Unix())
	}
}

func TestRemovedAccountIsNoLongerLeased(t *testing.T) {
	m := leasedManager(t, &fakeProvider{}, signIn(time.Hour))
	m.SetLeased("acct", true)
	if err := m.Remove("acct"); err != nil {
		t.Fatal(err)
	}
	if m.Leased("acct") {
		t.Error("the removed account is still leased, so an account added again under its ID would be too")
	}
}
