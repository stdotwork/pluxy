package cred

import (
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

func sharingManager(t *testing.T, p *fakeProvider, c protocol.Credential) *Manager {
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

func TestSharedRenewalPoint(t *testing.T) {
	for _, c := range []struct {
		name               string
		life               time.Duration
		unshared, isShared time.Duration
	}{
		{"a long token renews 15 minutes before it expires", 2 * time.Hour, 2*time.Hour - 5*time.Minute, 2*time.Hour - 15*time.Minute},
		{"a 20 minute token renews half way", 20 * time.Minute, 15 * time.Minute, 10 * time.Minute},
		{"never later than the extension asks", 8 * time.Minute, 3 * time.Minute, 3 * time.Minute},
	} {
		t.Run(c.name, func(t *testing.T) {
			m := sharingManager(t, &fakeProvider{lends: true}, signIn(c.life))
			rec, _ := m.Record("acct")
			exp := rec.Credential.ExpiresAt
			issued := rec.UpdatedAt
			near := func(got int64, want time.Duration) bool {
				d := time.Unix(got, 0).Sub(issued.Add(want))
				return d > -2*time.Second && d < 2*time.Second
			}
			if got := m.renewAtFor(rec); !near(got, c.unshared) {
				t.Errorf("not shared: renews at %s, want about %s after the sign-in (expires %s)", time.Unix(got, 0), c.unshared, time.Unix(exp, 0))
			}
			m.SetSharing(true)
			if got := m.renewAtFor(rec); !near(got, c.isShared) {
				t.Errorf("shared: renews at %s, want about %s after the sign-in (expires %s)", time.Unix(got, 0), c.isShared, time.Unix(exp, 0))
			}
		})
	}
}

func waitForARefresh(p *fakeProvider) {
	for deadline := time.Now().Add(30 * time.Second); p.refreshCalls() == 0 && time.Now().Before(deadline); {
		time.Sleep(50 * time.Millisecond)
	}
}

func TestSharedRenewsWithoutRequests(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := signIn(time.Hour)
		c.RefreshAt = time.Now().Add(time.Second).Unix()

		p := &fakeProvider{lends: true}
		m := sharingManager(t, p, c)
		time.Sleep(2500 * time.Millisecond)
		if n := p.refreshCalls(); n != 0 {
			t.Fatalf("an account not shared was renewed %d times with no request", n)
		}
		if m.shareWake != nil {
			t.Fatal("the background renewal runs though no account is shared")
		}

		p = &fakeProvider{lends: true}
		m = sharingManager(t, p, c)
		m.SetSharing(true)
		waitForARefresh(p)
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
	})
}

func TestSharedRenewalBacksOffAfterAFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := signIn(time.Hour)
		c.RefreshAt = time.Now().Unix()
		p := &fakeProvider{lends: true, fail: &llm.Error{Code: llm.CodeRateLimit, Status: 429, Scope: llm.ScopeCredential, Retryable: true, Message: "slow down"}}
		m := sharingManager(t, p, c)
		m.SetSharing(true)
		waitForARefresh(p)
		time.Sleep(2 * time.Second)
		if n := p.refreshCalls(); n != 1 {
			t.Errorf("refresh calls = %d, want 1: a failed renewal waits before the next", n)
		}
	})
}

func TestSharedRenewalRecoversFromAShortOutageWithNoRequest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := signIn(time.Hour)
		c.RefreshAt = time.Now().Unix()
		p := &fakeProvider{lends: true, fail: &llm.Error{Code: llm.CodeUnavailable, Scope: llm.ScopeEndpoint, Retryable: true, Message: "connection refused"}}
		m := sharingManager(t, p, c)
		m.SetSharing(true)
		waitForARefresh(p)
		p.mu.Lock()
		p.fail = nil
		p.mu.Unlock()
		eventually(t, "the sign-in is renewed", func() bool {
			rec, _ := m.Record("acct")
			return rec.Credential.AccessToken != c.AccessToken
		})
	})
}

func TestSharedStopsWhenNoLongerShared(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := signIn(time.Hour)
		c.RefreshAt = time.Now().Add(1500 * time.Millisecond).Unix()
		p := &fakeProvider{lends: true}
		m := sharingManager(t, p, c)
		m.SetSharing(true)
		m.SetSharing(false)
		time.Sleep(3 * time.Second)
		if n := p.refreshCalls(); n != 0 {
			t.Errorf("refresh calls = %d, want 0 once the account is no longer shared", n)
		}
	})
}

func TestSharedAccountAddedLater(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store, err := Open(FileBackend{Dir: filepath.Join(t.TempDir(), "credentials")})
		if err != nil {
			t.Fatal(err)
		}
		p := &fakeProvider{lends: true}
		m := NewManager(store, single{p}, Options{})
		t.Cleanup(m.Close)
		m.SetSharing(true)
		time.Sleep(200 * time.Millisecond)
		c := signIn(time.Hour)
		c.RefreshAt = time.Now().Add(time.Second).Unix()
		if _, err := m.Create(Record{ID: "late", Extension: provID, State: StateActive, Credential: c}); err != nil {
			t.Fatal(err)
		}
		waitForARefresh(p)
		if n := p.refreshCalls(); n != 1 {
			t.Errorf("refresh calls = %d, want 1 for an account signed in after it was marked shared", n)
		}
	})
}

func TestSharedRenewalCountsFromWhenTheTokenWasIssued(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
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
		m := NewManager(store, single{&fakeProvider{lends: true}}, Options{})
		t.Cleanup(m.Close)
		label := "renamed"
		rec, err := m.SetAccount("acct", nil, nil, &label)
		if err != nil {
			t.Fatal(err)
		}
		m.SetSharing(true)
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
		m = NewManager(reopened, single{&fakeProvider{lends: true}}, Options{})
		t.Cleanup(m.Close)
		m.SetSharing(true)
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
	})
}

func TestSharedRenewalOfARecordWithoutIssueTimeCountsFromItsLastUpdate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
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
		m := NewManager(store, single{&fakeProvider{lends: true}}, Options{})
		t.Cleanup(m.Close)
		label := "renamed"
		rec, err := m.SetAccount("acct", nil, nil, &label)
		if err != nil {
			t.Fatal(err)
		}
		m.SetSharing(true)
		if got, want := m.renewAtFor(rec), issued.Add(10*time.Minute).Unix(); got != want {
			t.Errorf("a record saved before issue times, edited 12 minutes in, renews %ds after the sign-in, want %ds",
				got-issued.Unix(), want-issued.Unix())
		}
	})
}

func TestASignInItsExtensionCannotLeaseIsNotShared(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := signIn(time.Hour)
		c.RefreshAt = time.Now().Add(time.Second).Unix()
		p := &fakeProvider{}
		m := sharingManager(t, p, c)
		m.SetSharing(true)
		if rec, _ := m.Record("acct"); m.Shared(rec) {
			t.Fatal("shared, though its extension has no lease operation")
		}
		time.Sleep(2500 * time.Millisecond)
		if n := p.refreshCalls(); n != 0 {
			t.Errorf("refresh calls = %d, want 0: only sign-ins devices can be lent renew in the background", n)
		}
	})
}
