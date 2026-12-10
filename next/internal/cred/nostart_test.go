package cred

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/internal/nostart"
)

func refreshedMarks(p *fakeProvider) []bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.noStart)
}

func TestBackgroundWorkLeavesAnEarlyRenewalToRequests(t *testing.T) {
	p := &fakeProvider{}
	m, store := newManager(t, p, 24*time.Hour)
	rec, _ := store.Get("acct")
	if _, err := store.Update("acct", rec.Registration, rec.Version, func(r *Record) {
		r.Credential.RefreshAt = time.Now().Add(-time.Second).Unix()
	}); err != nil {
		t.Fatal(err)
	}
	if c, _, e := m.Credential(nostart.With(context.Background()), provID, "acct"); e != nil || c.AccessToken != "access-0" {
		t.Fatalf("background Credential = %v, %v; want access-0, still valid", c, e)
	}
	settled(t, m)
	if n := p.refreshCalls(); n != 0 {
		t.Fatalf("background work renewed a still valid credential %d times; want it left to a request", n)
	}
	if c, _, e := m.Credential(context.Background(), provID, "acct"); e != nil || c.AccessToken != "access-0" {
		t.Fatalf("request Credential = %v, %v; want access-0 while it renews", c, e)
	}
	settled(t, m)
	if got := refreshedMarks(p); !slices.Equal(got, []bool{false}) {
		t.Fatalf("renewals (true: made for background work) = %v; want one, for the request", got)
	}
}

func TestBackgroundWorkRenewsAnExpiredCredentialWithoutStartingItsProvider(t *testing.T) {
	p := &fakeProvider{}
	m, _ := newManager(t, p, -time.Minute)
	if c, _, e := m.Credential(nostart.With(context.Background()), provID, "acct"); e != nil || c.AccessToken != "access-1" {
		t.Fatalf("background Credential = %v, %v; want the renewed access-1", c, e)
	}
	if got := refreshedMarks(p); !slices.Equal(got, []bool{true}) {
		t.Fatalf("renewals (true: made for background work) = %v; want one, asked not to start the provider", got)
	}
}

func TestARenewalRefusedForBackgroundWorkLeavesTheNextRequestFreeToRenew(t *testing.T) {
	p := &fakeProvider{stopped: true}
	m, store := newManager(t, p, -time.Minute)
	if c, _, e := m.Credential(nostart.With(context.Background()), provID, "acct"); e == nil {
		t.Fatalf("background Credential = %v; want an error, its provider is stopped", c)
	}
	if rec, _ := store.Get("acct"); rec.Renewing != nil {
		t.Fatalf("record after the refused renewal: renewing %+v; want the claim taken back", rec.Renewing)
	}
	if last := m.LastRenewalError(mustRecord(t, store)); last != nil {
		t.Fatalf("last renewal error = %v; want none, nothing was sent", last)
	}
	if c, _, e := m.Credential(context.Background(), provID, "acct"); e != nil || c.AccessToken != "access-1" {
		t.Fatalf("request Credential = %v, %v; want the renewed access-1", c, e)
	}
	if got := refreshedMarks(p); !slices.Equal(got, []bool{false}) || p.refused != 1 {
		t.Fatalf("renewals (true: made for background work) = %v, refused %d; want the refusal, then one renewal for the request", got, p.refused)
	}
}

func TestARequestWaitingOnARefusedBackgroundRenewalRenewsItself(t *testing.T) {
	p := &fakeProvider{stopped: true, gate: make(chan struct{}), started: make(chan struct{}, 2)}
	m, _ := newManager(t, p, -time.Minute)
	background := make(chan struct{})
	go func() {
		defer close(background)
		m.Credential(nostart.With(context.Background()), provID, "acct")
	}()
	wait(t, p.started)
	request := make(chan string, 1)
	go func() {
		c, _, e := m.Credential(context.Background(), provID, "acct")
		switch {
		case e != nil:
			request <- e.Message
		default:
			request <- c.AccessToken
		}
	}()
	for {
		m.mu.Lock()
		f := m.flights["acct"]
		m.mu.Unlock()
		if f != nil {
			break
		}
		time.Sleep(time.Millisecond)
	}
	time.Sleep(20 * time.Millisecond)
	p.gate <- struct{}{}
	wait(t, background)
	wait(t, p.started)
	p.gate <- struct{}{}
	select {
	case got := <-request:
		if got != "access-1" {
			t.Fatalf("request Credential = %q; want the renewed access-1", got)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the request never got a credential")
	}
}
