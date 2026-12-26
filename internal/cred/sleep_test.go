package cred

import (
	"context"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/testenv"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

func TestAFailedRenewalsWaitEndsWhenItsTimeIsUpOnEitherClock(t *testing.T) {
	refused := llm.Error{Code: llm.CodeRateLimit, Status: 429, Scope: llm.ScopeCredential, Retryable: true}
	lost := llm.Error{Code: llm.CodeUnavailable, Scope: llm.ScopeEndpoint}
	for _, tc := range []struct {
		name    string
		failure llm.Error
		setBack time.Duration
		asleep  bool
	}{
		{name: "refused/awake", failure: refused},
		{name: "refused/asleep", failure: refused, asleep: true},
		{name: "refused/clock set back 2 hours", failure: refused, setBack: 2 * time.Hour},
		{name: "lost/awake", failure: lost},
		{name: "lost/asleep", failure: lost, asleep: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &fakeProvider{fail: &tc.failure}
			m, _ := newManager(t, p, -4*time.Hour)
			c := &clock{t: time.Now()}
			m.now = c.now
			ask := func() (*protocol.Credential, *llm.Error) {
				cr, _, e := m.Credential(context.Background(), provID, "acct")
				return cr, e
			}
			if _, e := ask(); e == nil {
				t.Fatal("an expired sign-in was handed out")
			}
			p.mu.Lock()
			p.fail = nil
			p.mu.Unlock()

			c.set(testenv.MoveWallClock(t, c.now(), -tc.setBack))
			pass := func(d time.Duration) {
				if tc.asleep {
					c.set(testenv.MoveWallClock(t, c.now(), d))
				} else {
					c.set(c.now().Add(d))
				}
			}
			pass(failedBackoff - time.Second)
			if _, e := ask(); e == nil || e.RetryAfterMS != time.Second.Milliseconds() || p.refreshCalls() != 1 {
				t.Fatalf("a second before the wait is over: %+v after %d renewals, want to be told to wait 1s", e, p.refreshCalls())
			}
			pass(time.Second)
			if cr, e := ask(); e != nil || cr.AccessToken != "access-2" {
				t.Errorf("once the wait is over: %+v, %v; want the renewed access-2", cr, e)
			}
		})
	}
}
