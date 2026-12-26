package cred

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/sdk/protocol"
)

func TestAdoptRefusesAnAccountThatIsOn(t *testing.T) {
	m, store := newManager(t, &fakeProvider{}, time.Hour)
	before, _ := store.Get("acct")
	_, err := m.Adopt("acct", protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: "fake-access-9", RefreshToken: "fake-refresh-9"})
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("err = %v, want ErrConflict", err)
	}
	after, _ := store.Get("acct")
	if after.Credential.AccessToken != before.Credential.AccessToken || after.Credential.RefreshToken != before.Credential.RefreshToken || after.Version != before.Version {
		t.Errorf("the account changed: %+v, was %+v", after, before)
	}
}

func TestAdoptReplacesTheCredentialOfAnAccountThatIsOff(t *testing.T) {
	m, store := newManager(t, &fakeProvider{}, time.Hour)
	if _, err := m.SetDisabled("acct", true); err != nil {
		t.Fatal(err)
	}
	before, _ := store.Get("acct")
	next := protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: "fake-access-9", RefreshToken: "fake-refresh-9", ExpiresAt: time.Now().Add(time.Hour).Unix()}
	got, err := m.Adopt("acct", next)
	if err != nil {
		t.Fatal(err)
	}
	cur, _ := store.Get("acct")
	if cur.Credential.AccessToken != "fake-access-9" || cur.Credential.RefreshToken != "fake-refresh-9" || got.Credential.AccessToken != "fake-access-9" {
		t.Errorf("credential %+v", cur.Credential)
	}
	if cur.State != StateActive || cur.Reason != "" || !cur.Disabled {
		t.Errorf("state %q reason %q disabled %v, want active, no reason, still off", cur.State, cur.Reason, cur.Disabled)
	}
	if cur.Version <= before.Version {
		t.Errorf("version %d, was %d", cur.Version, before.Version)
	}
}

func TestAdoptClearsAnAccountThatNeedsReauth(t *testing.T) {
	m, store := newManager(t, &fakeProvider{}, time.Hour)
	if _, err := m.SetDisabled("acct", true); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Update("acct", mustRecord(t, store).Registration, mustRecord(t, store).Version, func(r *Record) {
		r.State, r.Reason = StateReauth, "refresh token reused"
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Adopt("acct", protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: "fake-access-9", RefreshToken: "fake-refresh-9"}); err != nil {
		t.Fatal(err)
	}
	if cur := mustRecord(t, store); cur.State != StateActive || cur.Reason != "" {
		t.Errorf("state %q reason %q", cur.State, cur.Reason)
	}
}

func mustRecord(t *testing.T, store *Store) Record {
	t.Helper()
	r, ok := store.Get("acct")
	if !ok {
		t.Fatal("no account")
	}
	return r
}

func TestSettleReturnsAtOnceWithNoRenewalInFlight(t *testing.T) {
	m, _ := newManager(t, &fakeProvider{}, time.Hour)
	done := make(chan error, 1)
	go func() { done <- m.Settle(context.Background(), "acct") }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Settle did not return")
	}
}

func TestSettleWaitsForARenewalInFlight(t *testing.T) {
	t.Parallel()
	p := &fakeProvider{gate: make(chan struct{}), started: make(chan struct{}, 1)}
	m, _ := newManager(t, p, -time.Minute)
	renewed := make(chan struct{})
	go func() {
		defer close(renewed)
		m.Credential(context.Background(), provID, "acct")
	}()
	wait(t, p.started)

	done := make(chan error, 1)
	go func() { done <- m.Settle(context.Background(), "acct") }()
	select {
	case err := <-done:
		t.Fatalf("Settle returned while a renewal was in flight: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	close(p.gate)
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Settle did not return after the renewal finished")
	}
	wait(t, renewed)
	m.mu.Lock()
	n := len(m.flights)
	m.mu.Unlock()
	if n != 0 {
		t.Errorf("%d renewals still in flight", n)
	}
}

func TestSettleGivesUpWhenItsContextEnds(t *testing.T) {
	t.Parallel()
	p := &fakeProvider{gate: make(chan struct{}), started: make(chan struct{}, 1)}
	m, _ := newManager(t, p, -time.Minute)
	go m.Credential(context.Background(), provID, "acct")
	wait(t, p.started)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := m.Settle(ctx, "acct"); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v, want deadline exceeded", err)
	}
	close(p.gate)
	settled(t, m)
}
