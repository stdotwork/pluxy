package route

import (
	"testing"
	"time"

	"github.com/stdotwork/pluxy/sdk/llm"
)

func coolingPair(t *testing.T, cfg Config, a, b time.Duration) *harness {
	t.Helper()
	h := newHarness(t, Config{Strategy: StrategyFillFirst}, accts("a", "b")...)
	h.on("a", rateLimited(a), rateLimited(a), ok())
	h.on("b", rateLimited(b), ok())
	if evs := h.run(h.req("m")); evs[0].Error == nil {
		t.Fatalf("got %+v, want both accounts limited", evs[0])
	}
	h.attempts = nil
	h.reload(cfg, accts("a", "b")...)
	return h
}

func TestWaitingOutACooldownStaysWithinMaxAccounts(t *testing.T) {
	h := coolingPair(t, Config{Strategy: StrategyFillFirst, MaxAccounts: 1, MaxWaitMS: 600_000}, time.Minute, 90*time.Second)
	h.runOK("m")
	h.wantAttempts("a", "a")
}

func TestARequestThatUsedItsAccountsDoesNotWaitForAnother(t *testing.T) {
	h := coolingPair(t, Config{Strategy: StrategyFillFirst, MaxAccounts: 1, MaxWaitMS: 70_000}, time.Minute, 65*time.Second)
	if evs := h.run(h.req("m")); evs[0].Error == nil || evs[0].Error.Code != llm.CodeRateLimit {
		t.Errorf("got %+v, want a's rate limit", evs[0])
	}
	h.wantAttempts("a")
}

func TestWaitingBeforeTheFirstTryUsesNoAccount(t *testing.T) {
	h := coolingPair(t, Config{Strategy: StrategyFillFirst, MaxAccounts: 1, MaxWaitMS: 600_000}, 90*time.Second, time.Minute)
	h.runOK("m")
	h.wantAttempts("b")
}

func TestAPreferredAccountStaysPreferredAfterAWait(t *testing.T) {
	h := newHarness(t, Config{Strategy: StrategyFillFirst, MaxWaitMS: 600_000}, accts("b", "a")...)
	h.on("a", rateLimited(time.Minute), ok())
	h.on("b", rateLimited(time.Minute), ok())
	req := h.req("m")
	req.Prefer = "a"
	h.run(req)
	h.wantAttempts("a", "b", "a")
}
