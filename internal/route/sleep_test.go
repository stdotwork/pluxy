package route

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/testenv"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

func (h *harness) sleepComputer(d time.Duration) {
	h.t.Helper()
	h.now = testenv.MoveWallClock(h.t, h.now, d)
}

func (h *harness) setClockBack(d time.Duration) {
	h.t.Helper()
	h.now = testenv.MoveWallClock(h.t, h.now, -d)
}

func (h *harness) serves() bool {
	h.t.Helper()
	return lastEvent(h.run(h.req("m"))).Type == llm.EventFinish
}

func TestAWaitEndsWhenItsTimeIsUpOnEitherClock(t *testing.T) {
	refused := func(n int, e llm.Error) func(h *harness) {
		return func(h *harness) {
			for range n {
				h.on("a", fail(e), ok())
				h.run(h.req("m"))
			}
		}
	}
	for _, wait := range []struct {
		name  string
		cfg   Config
		start func(h *harness)
		lasts time.Duration
	}{
		{"rate limit", Config{}, refused(1, llm.Error{Code: llm.CodeRateLimit, Status: 429, Retryable: true, Scope: llm.ScopeCredential, RetryAfterMS: time.Minute.Milliseconds()}), time.Minute},
		{"usage limit", Config{}, refused(1, llm.Error{Code: llm.CodeQuota, Status: 429, Retryable: true, Scope: llm.ScopeCredential, RetryAfterMS: (5 * time.Hour).Milliseconds()}), 5 * time.Hour},
		{"provider pause", Config{PauseProviderAfter: pausedAfter(1), DisableCooling: true}, refused(1, llm.Error{Code: llm.CodeUnavailable, Status: 503, Scope: llm.ScopeEndpoint}), time.Minute},
		{"account taken out", Config{}, refused(3, llm.Error{Code: llm.CodeAccountClosed, Status: 403, Scope: llm.ScopeCredential, Retryable: true}), banFirstCheck * defaultCheckEvery},
	} {
		for _, tc := range []struct {
			name string
			pass func(h *harness, d time.Duration)
		}{
			{"awake", func(h *harness, d time.Duration) { h.now = h.now.Add(d) }},
			{"asleep", func(h *harness, d time.Duration) { h.sleepComputer(d) }},
			{"clock set back 2 hours", func(h *harness, d time.Duration) { h.setClockBack(2 * time.Hour); h.now = h.now.Add(d) }},
		} {
			t.Run(wait.name+"/"+tc.name, func(t *testing.T) {
				for _, left := range []time.Duration{time.Second, 0} {
					h := newHarness(t, wait.cfg, accts("a")...)
					h.now = time.Now()
					wait.start(h)
					tc.pass(h, wait.lasts-left)
					if saved := h.r.state.Saved(h.now); len(saved) != 0 {
						t.Errorf("with %s left core saves %+v, want nothing worth keeping", left, saved)
					}
					if got, want := h.serves(), left == 0; got != want {
						t.Errorf("with %s of the %s left the account serves: %v, want %v", left, wait.lasts, got, want)
					}
				}
			})
		}
	}
}

func TestAfterSleepTheTimeLeftIsWhatTheWallClockSays(t *testing.T) {
	h := newHarness(t, Config{}, accts("a", "b")...)
	h.now = time.Now()
	reset := h.now.Add(5 * time.Hour)
	h.on("a", quotaOut(5*time.Hour))
	h.on("b", quotaOut(9*time.Hour))
	h.run(h.req("m"))
	h.sleepComputer(4 * time.Hour)

	e := lastEvent(h.run(h.req("m"))).Error
	if e == nil || e.RetryAfterMS != time.Hour.Milliseconds() {
		t.Errorf("an hour before the reset the client is told %+v, want to come back in 1 hour", e)
	}
	got := h.r.state.Health(Account{ID: "a"}, h.now, Hold{})
	if got.State != HealthExhausted || got.Until == nil || !got.Until.Equal(reset.Round(0)) {
		t.Errorf("health = %+v, want exhausted until %v", got, reset)
	}
	h.sleepComputer(time.Hour)
	if got := h.r.state.Health(Account{ID: "a"}, h.now, Hold{}); got.State != HealthOK {
		t.Errorf("after the reset health = %+v, want ok", got)
	}
}

func TestAfterSleepAClientOfASignedOutAccountIsToldTheTimeLeft(t *testing.T) {
	h := newHarness(t, Config{}, accts("a")...)
	h.now = time.Now()
	h.on("a", keyRefused())
	h.takeOut("m")
	h.sleepComputer(20 * time.Minute)
	for _, left := range []string{"10m0s", "1m0s"} {
		if e := lastEvent(h.run(h.req("m"))).Error; e == nil || !strings.Contains(e.Message, "(pluxy tries again in "+left+")") {
			t.Errorf("client told %+v, want pluxy to try again in %s", e, left)
		}
		h.now = h.now.Add(9 * time.Minute)
	}
}

func TestAfterSleepAClientOfARefusedAccountIsToldTheTimeLeft(t *testing.T) {
	h := newHarness(t, Config{}, accts("a")...)
	h.now = time.Now()
	h.on("a", fail(llm.Error{Code: llm.CodeAccountClosed, Status: 403, Scope: llm.ScopeCredential, Retryable: true}))
	h.takeOut("m")
	h.sleepComputer(40 * time.Minute)
	if e := lastEvent(h.run(h.req("m"))).Error; e == nil || !strings.Contains(e.Message, "(pluxy checks again in 20m0s)") {
		t.Errorf("client told %+v, want pluxy to check again in 20m0s", e)
	}
}

func TestAfterTheClockIsSetBackAClientIsToldTheWaitThatIsLeft(t *testing.T) {
	for name, tc := range map[string]struct {
		cfg    Config
		refuse script
		lasts  time.Duration
	}{
		"rate limit":     {Config{}, rateLimited(time.Minute), time.Minute},
		"usage limit":    {Config{}, usageLimited(5 * time.Hour), 5 * time.Hour},
		"provider pause": {Config{PauseProviderAfter: pausedAfter(1), DisableCooling: true}, fail(llm.Error{Code: llm.CodeUnavailable, Status: 503, Scope: llm.ScopeEndpoint}), time.Minute},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, tc.cfg, accts("a")...)
			h.now = time.Now()
			h.on("a", tc.refuse)
			h.run(h.req("m"))
			h.setClockBack(2 * time.Hour)
			h.now = h.now.Add(tc.lasts / 2)
			if e := lastEvent(h.run(h.req("m"))).Error; e == nil || e.RetryAfterMS != (tc.lasts/2).Milliseconds() {
				t.Errorf("client told %+v, want to come back in %s", e, tc.lasts/2)
			}
		})
	}
}

func TestAfterTheClockIsSetBackTheLongerOfTwoWaitsHolds(t *testing.T) {
	st, a, now := NewState(), &Account{ID: "a"}, time.Now()
	limit := func(d time.Duration) *llm.Error {
		return &llm.Error{Code: llm.CodeRateLimit, Status: 429, Scope: llm.ScopeCredential, RetryAfterMS: d.Milliseconds()}
	}
	st.failure(a, "m", 2, limit(time.Minute), now, 0)
	now = testenv.MoveWallClock(t, now, -2*time.Hour)
	for _, d := range []time.Duration{time.Hour, time.Second} {
		st.failure(a, "m", 1, limit(d), now, 0)
		if until, _, _ := st.availability(a, "m", now); until.Sub(now) != time.Hour {
			t.Errorf("after an older request is told to wait %s the account waits %s, want 1h", d, until.Sub(now))
		}
	}
}

type countedReadings struct{ asked int }

func (r *countedReadings) Reading(context.Context, Account) (*protocol.Quota, *llm.Error) {
	r.asked++
	return nil, &llm.Error{Code: llm.CodeUnavailable}
}

func TestAUsedUpAccountIsCheckedWithItsProviderAfterSleep(t *testing.T) {
	h := newHarness(t, Config{}, accts("a")...)
	h.now = time.Now()
	readings := &countedReadings{}
	h.r.UseReadings(readings)
	h.on("a", quotaOut(5*time.Hour))
	h.run(h.req("m"))
	h.sleepComputer(defaultCheckEvery - time.Second)
	h.r.Check(context.Background())
	if readings.asked != 0 {
		t.Fatal("the provider was asked before the check was due")
	}
	h.sleepComputer(time.Second)
	for range 2 {
		h.r.Check(context.Background())
		if readings.asked != 1 {
			t.Fatalf("the provider was asked %d times %s after the refusal, want once", readings.asked, defaultCheckEvery)
		}
	}
}

func TestAnAccountThatDidNotAnswerGetsItsTurnsBackAfterSleep(t *testing.T) {
	h := newHarness(t, Config{}, accts("a", "b")...)
	h.now = time.Now()
	h.on("a", noAnswer(), ok())
	h.runOK("m")
	h.wantAttempts("a", "b")
	h.sleepComputer(59 * time.Second)
	if n := h.triesOf("a", 4, 0); n != 0 {
		t.Errorf("a got %d of 4 requests with a second of its rest left, want 0", n)
	}
	h.sleepComputer(time.Second)
	if n := h.triesOf("a", 4, 0); n != 2 {
		t.Errorf("a got %d of 4 requests once its rest was over, want its turns back", n)
	}
}
