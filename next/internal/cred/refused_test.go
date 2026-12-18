package cred

import (
	"context"
	"path/filepath"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

func invalidGrant() *llm.Error {
	return &llm.Error{Code: llm.CodeAuth, Scope: llm.ScopeCredential, Message: "invalid_grant"}
}

func refuseWhileValid(t *testing.T, m *Manager, store *Store) Record {
	t.Helper()
	if c, _, e := m.Credential(context.Background(), provID, "acct"); e != nil || c.AccessToken != "access-0" {
		t.Fatalf("Credential before the renewal = %v, %v; want access-0", c, e)
	}
	settled(t, m)
	rec, _ := store.Get("acct")
	if rec.State != StateReauth || rec.Reason != "invalid_grant" {
		t.Fatalf("state %q reason %q after the refusal, want %q and invalid_grant", rec.State, rec.Reason, StateReauth)
	}
	return rec
}

func servesToken(t *testing.T, m *Manager, want string) {
	t.Helper()
	if c, _, e := m.Credential(context.Background(), provID, "acct"); e != nil || c.AccessToken != want {
		t.Errorf("Credential = %v, %v; want %s, which has not expired", c, e, want)
	}
	if c, e := m.StoredCredential(provID, "acct"); e != nil || c.AccessToken != want {
		t.Errorf("StoredCredential = %v, %v; want %s", c, e, want)
	}
	if len(m.Accounts()) != 1 {
		t.Errorf("routable accounts %v, want acct", m.Accounts())
	}
}

func heldForSignIn(t *testing.T, m *Manager) {
	t.Helper()
	if c, _, e := m.Credential(context.Background(), provID, "acct"); e == nil || e.Code != llm.CodeAuth {
		t.Errorf("Credential = %v, %v; want code auth", c, e)
	}
	if len(m.Accounts()) != 0 {
		t.Errorf("routable accounts %v, want none", m.Accounts())
	}
}

func TestRefusedRenewalServesTheTokenUntilItExpires(t *testing.T) {
	p := &fakeProvider{fail: invalidGrant()}
	m, store := newManager(t, p, 2*time.Minute)
	var offset atomic.Int64
	m.now = func() time.Time { return time.Now().Add(time.Duration(offset.Load())) }
	rec := refuseWhileValid(t, m, store)
	servesToken(t, m, "access-0")
	if until, lasts := m.LastsUntil(rec); !lasts || until.Unix() != rec.Credential.ExpiresAt {
		t.Errorf("LastsUntil = %v, %v; want the token's expiry", until, lasts)
	}
	if m.Rejected(context.Background(), "acct", rec.Version) {
		t.Error("Rejected reported a renewed credential")
	}
	if c := p.refreshCalls(); c != 1 {
		t.Errorf("refresh calls = %d, want 1: no renewal after the refusal", c)
	}
	offset.Store(int64(3 * time.Minute))
	heldForSignIn(t, m)
	if c := p.refreshCalls(); c != 1 {
		t.Errorf("refresh calls = %d after the expiry, want 1", c)
	}
}

func TestRefusedRenewalHoldsTheAccountWhenTheTokenExpires(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := &fakeProvider{fail: invalidGrant()}
		store, err := Open(FileBackend{Dir: filepath.Join(t.TempDir(), "credentials")})
		if err != nil {
			t.Fatal(err)
		}
		expires := time.Now().Add(2 * time.Second).Unix()
		if _, err := store.Create(Record{ID: "acct", Extension: provID, State: StateActive, Credential: protocol.Credential{
			Kind: protocol.CredentialOAuth, AccessToken: "access-0", RefreshToken: "refresh-0", ExpiresAt: expires}}); err != nil {
			t.Fatal(err)
		}
		m := NewManager(store, single{p}, Options{})
		t.Cleanup(m.Close)
		changes := make(chan struct{}, 10)
		m.OnChange(func() { changes <- struct{}{} })
		refuseWhileValid(t, m, store)
		wait(t, changes)
		servesToken(t, m, "access-0")
		wait(t, changes)
		if now := time.Now().Unix(); now < expires {
			t.Errorf("change notice at %d, before the expiry at %d", now, expires)
		}
		heldForSignIn(t, m)
	})
}

func TestRefusedRenewalSurvivesARestart(t *testing.T) {
	p := &fakeProvider{fail: invalidGrant()}
	m, store := newManager(t, p, 2*time.Minute)
	refuseWhileValid(t, m, store)
	m.Close()
	reopened, err := openStore(t, store.b)
	if err != nil {
		t.Fatal(err)
	}
	if rec, _ := reopened.Get("acct"); rec.State != StateReauth {
		t.Fatalf("state %q after a restart, want %q", rec.State, StateReauth)
	}
	again := &fakeProvider{fail: invalidGrant()}
	m = NewManager(reopened, single{again}, Options{})
	t.Cleanup(m.Close)
	servesToken(t, m, "access-0")
	settled(t, m)
	if c := again.refreshCalls(); c != 0 {
		t.Errorf("refresh calls after the restart = %d, want 0", c)
	}
	m.mu.Lock()
	_, lapsing := m.lapsing["acct"]
	m.mu.Unlock()
	if !lapsing {
		t.Error("the restarted manager does not hold the account when its token expires")
	}
}

func TestRefusedRenewalOfATokenWithoutExpiryHoldsAtOnce(t *testing.T) {
	p := &fakeProvider{fail: invalidGrant()}
	m, store := newManager(t, p, time.Hour)
	cur, _ := store.Get("acct")
	if _, err := store.Update("acct", cur.Registration, cur.Version, func(r *Record) { r.Credential.ExpiresAt = 0 }); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Refresh(context.Background(), "acct"); err == nil {
		t.Fatal("Refresh succeeded although the provider refused the grant")
	}
	rec, _ := store.Get("acct")
	if rec.State != StateReauth {
		t.Fatalf("state %q, want %q", rec.State, StateReauth)
	}
	if _, lasts := m.LastsUntil(rec); lasts {
		t.Error("a token of unknown lifetime is said to last")
	}
	heldForSignIn(t, m)
}

func signInAgain(t *testing.T, store *Store, access string, expiresIn time.Duration) {
	t.Helper()
	cur, _ := store.Get("acct")
	if _, err := store.Update("acct", cur.Registration, cur.Version, func(r *Record) {
		r.Credential = protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: access, RefreshToken: "refresh-" + access, ExpiresAt: time.Now().Add(expiresIn).Unix()}
		r.State, r.Reason = StateActive, ""
	}); err != nil {
		t.Fatal(err)
	}
}

func noticed(m *Manager) <-chan struct{} {
	changes := make(chan struct{}, 10)
	m.OnChange(func() { changes <- struct{}{} })
	return changes
}

func TestRefusedRenewalIsHeldSoonAfterExpiryWhateverTheTimerSaw(t *testing.T) {
	was := expiryRecheck
	expiryRecheck = 20 * time.Millisecond
	t.Cleanup(func() { expiryRecheck = was })
	p := &fakeProvider{fail: invalidGrant()}
	m, store := newManager(t, p, 2*time.Minute)
	var offset atomic.Int64
	m.now = func() time.Time { return time.Now().Add(time.Duration(offset.Load())) }
	changes := noticed(m)
	refuseWhileValid(t, m, store)
	wait(t, changes)
	servesToken(t, m, "access-0")
	offset.Store(int64(3 * time.Minute))
	wait(t, changes)
	heldForSignIn(t, m)
}

func TestARefusalWithAnEarlierExpiryIsHeldAtThatExpiry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := &fakeProvider{fail: invalidGrant()}
		m, store := newManager(t, p, 2*time.Minute)
		changes := noticed(m)
		refuseWhileValid(t, m, store)
		wait(t, changes)
		synctest.Wait()
		signInAgain(t, store, "access-new", 2*time.Second)
		expires := time.Now().Add(2 * time.Second).Unix()
		if c, _, e := m.Credential(context.Background(), provID, "acct"); e != nil || c.AccessToken != "access-new" {
			t.Fatalf("Credential after the new sign-in = %v, %v; want access-new", c, e)
		}
		settled(t, m)
		wait(t, changes)
		servesToken(t, m, "access-new")
		wait(t, changes)
		if now := time.Now().Unix(); now < expires {
			t.Errorf("change notice at %d, before the new token's expiry at %d", now, expires)
		}
		heldForSignIn(t, m)
	})
}

func TestRemovingARefusedAccountEndsItsWaitForExpiry(t *testing.T) {
	p := &fakeProvider{fail: invalidGrant()}
	m, store := newManager(t, p, time.Hour+2*time.Minute)
	cur, _ := store.Get("acct")
	if _, err := store.Update("acct", cur.Registration, cur.Version, func(r *Record) { r.Credential.RefreshAt = time.Now().Unix() }); err != nil {
		t.Fatal(err)
	}
	refuseWhileValid(t, m, store)
	if err := m.Remove("acct"); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		m.mu.Lock()
		_, waiting := m.lapsing["acct"]
		m.mu.Unlock()
		if !waiting {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("core still waits for the expiry of a removed account")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func refuseAfterA401(t *testing.T, m *Manager, store *Store) {
	t.Helper()
	rec, _ := store.Get("acct")
	if m.Rejected(context.Background(), "acct", rec.Version) {
		t.Fatal("Rejected reported a renewed credential although the provider refused the grant")
	}
	if rec, _ := store.Get("acct"); rec.State != StateReauth {
		t.Fatalf("state %q, want %q", rec.State, StateReauth)
	}
}

func TestRefusedRenewalAfterA401HoldsAtOnce(t *testing.T) {
	p := &fakeProvider{fail: invalidGrant()}
	m, store := newManager(t, p, time.Hour)
	var toldHeld atomic.Bool
	m.OnChange(func() {
		if rec, _ := store.Get("acct"); !m.Serves(rec) {
			toldHeld.Store(true)
		}
	})
	refuseAfterA401(t, m, store)
	if !toldHeld.Load() {
		t.Error("Rejected returned before it reported that the account no longer serves")
	}
	heldForSignIn(t, m)
	if rec, _ := store.Get("acct"); m.Serves(rec) {
		t.Error("an account whose token and renewal the provider refused still serves")
	}
	if _, lasts := m.LastsUntil(func() Record { r, _ := store.Get("acct"); return r }()); lasts {
		t.Error("LastsUntil says the refused token lasts")
	}
	if c := p.refreshCalls(); c != 1 {
		t.Errorf("refresh calls = %d, want 1", c)
	}
	signInAgain(t, store, "access-new", time.Hour)
	servesToken(t, m, "access-new")
}

func TestATokenRefusedBeforeARestartServesAgainAfterIt(t *testing.T) {
	p := &fakeProvider{fail: invalidGrant()}
	m, store := newManager(t, p, time.Hour)
	refuseAfterA401(t, m, store)
	heldForSignIn(t, m)
	m.Close()
	reopened, err := openStore(t, store.b)
	if err != nil {
		t.Fatal(err)
	}
	m = NewManager(reopened, single{&fakeProvider{fail: invalidGrant()}}, Options{})
	t.Cleanup(m.Close)
	servesToken(t, m, "access-0")
	if rec, _ := reopened.Get("acct"); m.Rejected(context.Background(), "acct", rec.Version) {
		t.Error("Rejected reported a renewed credential")
	}
}

func onHold() *llm.Error {
	return &llm.Error{Code: llm.CodeAccountClosed, Scope: llm.ScopeCredential, Message: "Your account is on hold and can't use Claude Code. View details or appeal: https://claude.ai/restricted"}
}

func TestRenewalRefusedForAHeldAccountStopsAndHoldsIt(t *testing.T) {
	p := &fakeProvider{fail: onHold()}
	m, store := newManager(t, p, 2*time.Minute)
	var offset atomic.Int64
	m.now = func() time.Time { return time.Now().Add(time.Duration(offset.Load())) }
	if _, _, e := m.Credential(context.Background(), provID, "acct"); e != nil {
		t.Fatalf("Credential before the renewal = %v", e)
	}
	settled(t, m)
	rec, _ := store.Get("acct")
	if rec.State != StateHeld || rec.Reason != onHold().Message {
		t.Fatalf("state %q reason %q after the refusal, want %q and the provider's words", rec.State, rec.Reason, StateHeld)
	}
	if _, lasts := m.LastsUntil(rec); lasts {
		t.Error("an account on hold still serves with its access token")
	}
	if len(m.Accounts()) != 0 {
		t.Errorf("routable accounts %v, want none", m.Accounts())
	}
	for _, later := range []time.Duration{time.Minute, 10 * time.Minute, 3 * time.Hour} {
		offset.Store(int64(later))
		if _, _, e := m.Credential(context.Background(), provID, "acct"); e == nil {
			t.Errorf("Credential %s later served an account on hold", later)
		}
	}
	if c := p.refreshCalls(); c != 1 {
		t.Errorf("refresh calls = %d, want 1: no renewal after the hold", c)
	}
}

func TestRefreshByHandClearsAHoldThatLifted(t *testing.T) {
	p := &fakeProvider{fail: onHold()}
	m, store := newManager(t, p, 2*time.Minute)
	if _, _, e := m.Credential(context.Background(), provID, "acct"); e != nil {
		t.Fatalf("Credential before the renewal = %v", e)
	}
	settled(t, m)
	if rec, _ := store.Get("acct"); rec.State != StateHeld {
		t.Fatalf("state %q, want %q", rec.State, StateHeld)
	}
	p.mu.Lock()
	p.fail = nil
	p.mu.Unlock()
	rec, err := m.Refresh(context.Background(), "acct")
	if err != nil || rec.State != StateActive || rec.Reason != "" {
		t.Fatalf("Refresh after the hold lifted = state %q reason %q, %v; want active", rec.State, rec.Reason, err)
	}
}

func TestAnExpiredCredentialRefusedForAHoldAnswersAccountClosed(t *testing.T) {
	p := &fakeProvider{fail: onHold()}
	m, store := newManager(t, p, -time.Minute)
	_, _, e := m.Credential(context.Background(), provID, "acct")
	if e == nil || e.Code != llm.CodeAccountClosed || e.Retryable {
		t.Fatalf("Credential = %+v, want a terminal account_closed", e)
	}
	if rec, _ := store.Get("acct"); rec.State != StateHeld {
		t.Fatalf("state %q, want %q", rec.State, StateHeld)
	}
	if _, _, e := m.Credential(context.Background(), provID, "acct"); e == nil {
		t.Error("a second Credential served an account on hold")
	}
	if c := p.refreshCalls(); c != 1 {
		t.Errorf("refresh calls = %d, want 1", c)
	}
}
