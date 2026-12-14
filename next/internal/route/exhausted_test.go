package route

import (
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/llm"
)

func wantExhausted(t *testing.T, e *llm.Error, now time.Time, wait time.Duration, stop bool) {
	t.Helper()
	x := e.Exhausted
	if x == nil {
		t.Fatalf("error %q is not marked exhausted", e.Message)
	}
	want := time.Time{}
	if wait > 0 {
		want = now.Add(wait)
	}
	if !x.At.Equal(now) || !x.Until.Equal(want) {
		t.Errorf("exhausted = %+v, want at %v until %v", *x, now, want)
	}
	if got := WaitCannotHelp(e); got != stop {
		t.Errorf("WaitCannotHelp = %v, want %v", got, stop)
	}
}

func TestExhaustedNamesTheSoonestAccount(t *testing.T) {
	h := newHarness(t, Config{}, accts("a", "b")...)
	h.on("a", rateLimited(6831*time.Second))
	h.on("b", rateLimited(2*time.Hour))
	wantExhausted(t, lastError(t, h.run(h.req("m"))), h.now, 6831*time.Second, true)
	e := lastError(t, h.run(h.req("m")))
	if e.ProviderCode != "model_cooldown" {
		t.Fatalf("second request: %+v, want core's cooling reply", e)
	}
	wantExhausted(t, e, h.now, 6831*time.Second, true)
	h.wantAttempts("a", "b")

	h = newHarness(t, Config{}, accts("a")...)
	h.on("a", rateLimited(30*time.Second))
	wantExhausted(t, lastError(t, h.run(h.req("m"))), h.now, 30*time.Second, false)

	h = newHarness(t, Config{}, accts("a")...)
	h.on("a", rateLimited(usageLimitMinReset))
	wantExhausted(t, lastError(t, h.run(h.req("m"))), h.now, usageLimitMinReset, false)
}

func TestNotExhaustedWhileAnAccountCanServe(t *testing.T) {
	h := newHarness(t, Config{Strategy: StrategyFillFirst}, Account{ID: "a", Priority: 1}, Account{ID: "b"})
	h.on("a", rateLimited(2*time.Hour))
	h.on("b", fail(llm.Error{Code: llm.CodeInvalidRequest, Status: 400, Scope: llm.ScopeRequest, Message: "bad request"}))
	if e := lastError(t, h.run(h.req("m"))); e.Exhausted != nil || WaitCannotHelp(e) {
		t.Errorf("a refused request: exhausted %+v", e.Exhausted)
	}

	h = newHarness(t, Config{}, Account{ID: "a", MaxConcurrency: 1})
	s := h.r.Generate(t.Context(), h.req("m"))
	s.Next()
	if e := lastError(t, h.run(h.req("m"))); e.ProviderCode != "accounts_busy" || e.Exhausted != nil {
		t.Errorf("a busy account: %+v, exhausted %+v", e, e.Exhausted)
	}
	s.Close()
}

func TestExhaustedWithNoAccountComingBack(t *testing.T) {
	h := newHarness(t, Config{}, Account{ID: "h", Held: HealthNeedsLogin}, Account{ID: "off", Held: HealthDisabled})
	wantExhausted(t, lastError(t, h.run(h.req("m"))), h.now, 0, true)

	h = newHarness(t, Config{}, accts("a")...)
	h.on("a", fail(llm.Error{Code: llm.CodeAccountClosed, Status: 403, Retryable: true, Scope: llm.ScopeCredential}))
	for range h.r.state.takeOutAfter - 1 {
		if e := lastError(t, h.run(h.req("m"))); e.Exhausted != nil {
			t.Fatalf("a failure before a is taken out: %+v, want no exhausted mark: a still serves", e.Exhausted)
		}
	}
	wantExhausted(t, lastError(t, h.run(h.req("m"))), h.now, 0, true)
	wantExhausted(t, lastError(t, h.run(h.req("m"))), h.now, 0, true)

	h = newHarness(t, Config{}, Account{ID: "h", Held: HealthNeedsLogin}, Account{ID: "a"})
	h.on("a", rateLimited(2*time.Minute))
	wantExhausted(t, lastError(t, h.run(h.req("m"))), h.now, 2*time.Minute, false)
}

func TestExhaustedWhenTheProviderDoesNotRun(t *testing.T) {
	down := fail(llm.Error{Code: llm.CodeExtensionUnavailable, Message: "extension x does not run"})
	h := newHarness(t, Config{Strategy: StrategyFillFirst}, Account{ID: "a", Extension: "x", Priority: 1}, Account{ID: "b", Extension: "x"})
	h.on("a", down)
	wantExhausted(t, lastError(t, h.run(h.req("m"))), h.now, 0, true)
	h.wantAttempts("a")

	h = newHarness(t, Config{}, Account{ID: "a", Extension: "x"})
	h.on("a", fail(llm.Error{Code: llm.CodeExtensionUnavailable, Message: "extension x crashed; restarting in 2s", RetryAfterMS: 2000}))
	wantExhausted(t, lastError(t, h.run(h.req("m"))), h.now, 2*time.Second, false)
}

func TestRetryableModeMarksOnlyAQuotaResetRetryable(t *testing.T) {
	h := newHarness(t, Config{QuotaResponseMode: QuotaRetryable}, accts("a", "b")...)
	h.on("a", quotaOut(6831*time.Second))
	h.on("b", quotaOut(2*time.Hour))
	e := lastError(t, h.run(h.req("m")))
	until, ok := RetryableUntil(e)
	if !ok || !until.Equal(h.now.Add(6831*time.Second)) || WaitCannotHelp(e) {
		t.Errorf("quota out, reset in 6831s: until %v, retryable %v, WaitCannotHelp %v; want the soonest reset, retryable and not stopped", until, ok, WaitCannotHelp(e))
	}

	for name, s := range map[string]script{"a rate limit": rateLimited(time.Hour), "a server error": serverError(), "an unreachable upstream": unreachable()} {
		h = newHarness(t, Config{QuotaResponseMode: QuotaRetryable}, accts("a")...)
		h.on("a", s)
		e = lastError(t, h.run(h.req("m")))
		if _, ok := RetryableUntil(e); ok {
			t.Errorf("%s in retryable mode: marked retryable, want only a quota reset to be", name)
		}
	}

	h = newHarness(t, Config{QuotaResponseMode: QuotaRetryable}, Account{ID: "h", Held: HealthNeedsLogin})
	e = lastError(t, h.run(h.req("m")))
	if _, ok := RetryableUntil(e); ok || !WaitCannotHelp(e) {
		t.Errorf("retryable mode, needs sign-in: retryable %v, WaitCannotHelp %v; want not retryable and stopped", ok, WaitCannotHelp(e))
	}

	h = newHarness(t, Config{QuotaResponseMode: QuotaUsageLimit}, accts("a")...)
	h.on("a", quotaOut(2*time.Hour))
	e = lastError(t, h.run(h.req("m")))
	if _, ok := RetryableUntil(e); ok || !WaitCannotHelp(e) {
		t.Errorf("usage-limit mode: retryable %v, WaitCannotHelp %v; want not retryable and stopped", ok, WaitCannotHelp(e))
	}
}
