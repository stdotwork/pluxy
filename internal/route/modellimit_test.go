package route

import (
	"testing"
	"time"

	"github.com/stdotwork/pluxy/sdk/llm"
)

const limitWords = "This request would exceed your account's rate limit. Please try again later."

func (h *harness) modelLimited(in time.Duration) script {
	return fail(llm.Error{Code: llm.CodeRateLimit, Status: 429, Retryable: true, Scope: llm.ScopeModel, Message: limitWords, LimitResetsAt: h.now.Add(in).Unix()})
}

func TestAModelsOwnLimitIsToldAndStillTried(t *testing.T) {
	h := newHarness(t, Config{}, accts("a")...)
	const week = 6 * 24 * time.Hour
	reset := h.now.Add(week).Truncate(time.Second).UTC()
	h.on("a", h.modelLimited(week))

	told := func(want string) *llm.Error {
		t.Helper()
		e := lastError(t, h.run(h.req("m")))
		if e.Message != want || e.Code != llm.CodeRateLimit || e.Status != 429 {
			t.Errorf("reply %d %s %q\nwant %q", e.Status, e.Code, e.Message, want)
		}
		return e
	}
	note := func() string {
		return ` (the provider says the limit on model "m" resets in ` + llm.WholeSeconds(reset.Sub(h.now)).String() + `)`
	}
	told(limitWords + note())
	if e := told(`every account for model "m" is cooling down; try again in 1s` + note()); e.RetryAfterMS > 1000 {
		t.Errorf("retry after %d ms, want at most a second: the limit may open before its reset", e.RetryAfterMS)
	}
	h.wantAttempts("a")
	limited := func(when string) {
		t.Helper()
		got := h.healthOf("a")
		if got.State != HealthOK || got.Model != "m" || got.Why != "model m: "+limitWhy || got.Source != SourceProvider || got.Until == nil || !got.Until.Equal(reset) || got.Action != ActionWait {
			t.Errorf("%s: health %+v, want ok with the model and its reset at %v", when, got, reset)
		}
	}
	limited("while the model is held back")

	h.now = h.now.Add(2 * time.Second)
	limited("while the model may be tried")
	h.now = h.now.Add(5 * time.Hour)
	h.on("a", ok())
	h.runOK("other")
	limited("hours later, with another model answering")

	h.runOK("m")
	h.wantAttempts("a", "a", "a")
	if got := h.healthOf("a"); got.State != HealthOK || got.Why != "" || got.Until != nil {
		t.Errorf("once the model answered: health %+v, want ok with nothing to say", got)
	}
}

func TestAModelLimitThatResetIsForgotten(t *testing.T) {
	h := newHarness(t, Config{}, accts("a")...)
	h.on("a", h.modelLimited(time.Hour), fail(llm.Error{Code: llm.CodeRateLimit, Status: 429, Retryable: true, Scope: llm.ScopeModel, Message: limitWords}))
	h.run(h.req("m"))
	h.now = h.now.Add(time.Hour)
	if got := h.healthOf("a"); got.Why != "" {
		t.Errorf("after the reset: health %+v, want nothing to say", got)
	}
	if e := lastError(t, h.run(h.req("m"))); e.Message != limitWords {
		t.Errorf("a later limit without a reset says %q", e.Message)
	}
}

func TestAModelLimitCoreCannotShowIsLeftOut(t *testing.T) {
	for name, limit := range map[string]llm.Error{
		"of the whole account":   {Scope: llm.ScopeCredential, LimitResetsAt: 48 * 60 * 60},
		"too far off to believe": {Scope: llm.ScopeModel, LimitResetsAt: 400 * 24 * 60 * 60},
	} {
		h := newHarness(t, Config{}, accts("a")...)
		limit.Code, limit.Status, limit.Retryable, limit.Message = llm.CodeRateLimit, 429, true, limitWords
		limit.LimitResetsAt += h.now.Unix()
		h.on("a", fail(limit))
		if e := lastError(t, h.run(h.req("m"))); e.Message != limitWords {
			t.Errorf("%s: reply %q, want the provider's words alone", name, e.Message)
		}
		if got := h.healthOf("a"); got.State != HealthCooling || got.Until.Sub(h.now) > time.Second {
			t.Errorf("%s: health %+v, want the short cooldown", name, got)
		}
	}
}

func TestTheSoonestModelLimitIsTold(t *testing.T) {
	h := newHarness(t, Config{Strategy: StrategyFillFirst}, accts("a", "b")...)
	h.on("a", h.modelLimited(48*time.Hour))
	h.on("b", h.modelLimited(time.Hour))
	if e := lastError(t, h.run(h.req("m"))); e.Message != limitWords+` (the provider says the limit on model "m" resets in 1h0m0s)` {
		t.Errorf("both limited: %q, want the soonest reset", e.Message)
	}

	h = newHarness(t, Config{Strategy: StrategyFillFirst}, accts("a", "b")...)
	h.on("a", h.modelLimited(48*time.Hour))
	h.on("b", fail(llm.Error{Code: llm.CodeRateLimit, Status: 429, Retryable: true, Scope: llm.ScopeModel, Message: "Slow down.", RetryAfterMS: 30_000}))
	if e := lastError(t, h.run(h.req("m"))); e.Message != "Slow down." {
		t.Errorf("one limited, one only for 30 seconds: %q, want no reset two days away", e.Message)
	}
	h.wantAttempts("a", "b")
}

func TestAHeldAccountIsShownBeforeAModelLimit(t *testing.T) {
	h := newHarness(t, Config{}, accts("a")...)
	h.on("a", h.modelLimited(48*time.Hour), fail(llm.Error{Code: llm.CodeQuota, Status: 429, Retryable: true, Scope: llm.ScopeCredential, RetryAfterMS: time.Hour.Milliseconds()}))
	h.run(h.req("m"))
	h.run(h.req("other"))
	if got := h.healthOf("a"); got.State != HealthExhausted || got.Until == nil || got.Until.Sub(h.now) != time.Hour {
		t.Errorf("health %+v, want the account's own limit first", got)
	}
}
