package cred

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/sdk/llm"
)

func waitFrom(t *testing.T, m *Manager) time.Duration {
	t.Helper()
	_, _, e := m.Credential(context.Background(), provID, "acct")
	if e == nil {
		t.Fatal("Credential handed out an expired sign-in")
	}
	return time.Duration(e.RetryAfterMS) * time.Millisecond
}

func (p *rotatingProvider) failUnsent(n int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.unsent = n
}

func (p *rotatingProvider) unsentLeft() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.unsent
}

func TestARequestAfterAShortOutageRenewsAtOnce(t *testing.T) {
	m, _, p, c, _ := unansweredSetup(t, -time.Minute)
	p.failUnsent(1)
	if got := waitFrom(t, m); got != time.Second {
		t.Fatalf("after a renewal that never reached the provider the account waits %s, want 1s", got)
	}
	if got := waitFrom(t, m); got != time.Second {
		t.Fatalf("a request during the wait is told %s, want 1s", got)
	}
	if sent := p.sentTokens(); len(sent) != 0 {
		t.Fatalf("a request during the wait renewed: %v", sent)
	}

	c.set(c.now().Add(time.Second))
	p.fakeProvider.gate = make(chan struct{})
	p.fakeProvider.started = make(chan struct{}, 20)
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			if cr, _, e := m.Credential(context.Background(), provID, "acct"); e != nil || cr.AccessToken != "access-1" {
				t.Errorf("Credential = %v, %v; want the renewed access-1", cr, e)
			}
		})
	}
	wait(t, p.fakeProvider.started)
	close(p.fakeProvider.gate)
	wg.Wait()
	if sent := p.sentTokens(); len(sent) != 1 {
		t.Errorf("refresh tokens sent = %v, want one renewal for all requests", sent)
	}
}

func TestAnOutageThatLastsIsTriedOnceAMinute(t *testing.T) {
	t.Parallel()
	m, _, p, c, _ := unansweredSetup(t, -time.Minute)
	const many = 1_000_000
	p.failUnsent(many)
	for i, want := range []time.Duration{1, 2, 4, 8, 16, 32, 60, 60} {
		want *= time.Second
		if got := waitFrom(t, m); got != want {
			t.Fatalf("after %d renewals that never reached the provider the account waits %s, want %s", i+1, got, want)
		}
		c.set(c.now().Add(want - time.Millisecond))
		waitFrom(t, m)
		if tries := many - p.unsentLeft(); tries != i+1 {
			t.Fatalf("%d renewals tried before the wait was over, want %d", tries, i+1)
		}
		c.set(c.now().Add(time.Millisecond))
	}

	before := p.unsentLeft()
	for range 3 * 60 * 60 {
		c.set(c.now().Add(time.Second))
		waitFrom(t, m)
	}
	if tries := before - p.unsentLeft(); tries > 3*60+1 {
		t.Errorf("a provider unreachable for 3 hours was tried %d times, want once a minute", tries)
	}

	p.failUnsent(0)
	c.set(c.now().Add(time.Minute))
	if tok := credentialNow(t, m); tok != "access-1" {
		t.Fatalf("token = %q, want access-1", tok)
	}
	c.set(c.now().Add(11 * time.Hour))
	p.failUnsent(1)
	if got := waitFrom(t, m); got != time.Second {
		t.Errorf("the first failure after a renewal that worked waits %s, want 1s", got)
	}
}

func TestOnlyARenewalThatNeverReachedTheProviderIsTriedAgainSoon(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		fail llm.Error
		want time.Duration
	}{
		"connection refused":            {llm.Error{Code: llm.CodeUnavailable, Scope: llm.ScopeEndpoint, Retryable: true}, time.Second},
		"extension not running":         {llm.Error{Code: llm.CodeExtensionUnavailable}, time.Second},
		"extension names a wait":        {llm.Error{Code: llm.CodeExtensionUnavailable, RetryAfterMS: 90_000}, 90 * time.Second},
		"no clear answer":               {llm.Error{Code: llm.CodeUnavailable, Scope: llm.ScopeEndpoint}, 5 * time.Minute},
		"server error":                  {llm.Error{Code: llm.CodeUnavailable, Scope: llm.ScopeEndpoint, Status: 503}, 5 * time.Minute},
		"extension ran out of time":     {llm.Error{Code: llm.CodeExtensionTimeout, Scope: llm.ScopeEndpoint}, 5 * time.Minute},
		"extension crashed":             {llm.Error{Code: llm.CodeExtensionCrashed}, 5 * time.Minute},
		"rate limited":                  {llm.Error{Code: llm.CodeRateLimit, Scope: llm.ScopeCredential, Status: 429, Retryable: true}, 5 * time.Minute},
		"rate limited and names a wait": {llm.Error{Code: llm.CodeRateLimit, Scope: llm.ScopeCredential, Status: 429, Retryable: true, RetryAfterMS: 20_000}, 20 * time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			m, _, _, _, _ := unansweredSetup(t, -time.Minute)
			tc.fail.Message = name
			m.provs = single{&fakeProvider{fail: &tc.fail}}
			if got := waitFrom(t, m); got != tc.want {
				t.Errorf("the account waits %s, want %s", got, tc.want)
			}
		})
	}
}

func TestAnUnreachedRetryLeavesALostRenewalItsWait(t *testing.T) {
	m, store, p, c, _ := unansweredSetup(t, 4*24*time.Hour)
	p.lose = 1
	credentialNow(t, m)
	lost := c.now()
	rec, _ := store.Get("acct")
	p.failUnsent(1)
	c.set(lost.Add(failedBackoff))
	m.Rejected(context.Background(), "acct", rec.Version)
	if left := p.unsentLeft(); left != 0 {
		t.Fatal("no renewal was tried 5 minutes after the lost one")
	}
	c.set(c.now().Add(time.Hour))
	if tok := credentialNow(t, m); tok != "access-0" {
		t.Fatalf("token = %q, want the signed-in access-0", tok)
	}
	if sent := p.sentTokens(); len(sent) != 1 {
		t.Errorf("refresh tokens sent = %v: a retry that never left let the spent token go out again", sent)
	}
	if rec, _ := store.Get("acct"); rec.Renewing == nil || !rec.Renewing.Since.Equal(lost) {
		t.Errorf("note = %+v, want the one of the lost renewal from %v", rec.Renewing, lost)
	}
}
