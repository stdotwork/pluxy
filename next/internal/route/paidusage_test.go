package route

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

func paidUsageReading(now time.Time, window, extra protocol.QuotaLimit) *protocol.Quota {
	window.ResetsAt = now.Add(3 * time.Hour).Unix()
	return &protocol.Quota{Limits: []protocol.QuotaLimit{window, extra}}
}

func fiveHour(used float64, models ...string) protocol.QuotaLimit {
	return protocol.QuotaLimit{ID: "five_hour", UsedPercent: pct(used), WindowSeconds: 5 * 3600, Models: models}
}

func paidUsageOn() protocol.QuotaLimit {
	return protocol.QuotaLimit{ID: "paid", Paid: true, UsedPercent: pct(2.4), Unit: "usd"}
}

func paidPlan(h *harness, model string) (order []string, left map[string]PlanLeftOut) {
	p := h.r.Plan(context.Background(), PlanRequest{Model: model})
	left = map[string]PlanLeftOut{}
	for _, s := range p.Order {
		order = append(order, s.ID)
	}
	for _, l := range p.LeftOut {
		left[l.ID] = l
	}
	return order, left
}

func TestPaidUsageIsNotSpentUnlessTheAccountSaysSo(t *testing.T) {
	h := newHarness(t, Config{}, accts("a", "b")...)
	h.r.state.NoteQuota("a", paidUsageReading(h.now, fiveHour(100), paidUsageOn()), h.now, h.now)

	order, left := paidPlan(h, "m")
	if !slices.Equal(order, []string{"b"}) {
		t.Fatalf("order = %v, want b alone", order)
	}
	l := left["a"]
	if l.Reason != LeftPaidUsage || l.State != LeftPaidUsage || l.Until == nil || !l.Until.Equal(h.now.Add(3*time.Hour)) || l.Why == "" {
		t.Errorf("a left out as %+v", l)
	}
	h.runOK("m")
	h.runOK("m")
	h.wantAttempts("b", "b")

	h.reload(Config{}, Account{ID: "a", SpendPaidUsage: true}, Account{ID: "b"})
	if order, _ := paidPlan(h, "m"); !slices.Contains(order, "a") {
		t.Errorf("order = %v, want a let in by spend_paid_usage", order)
	}
}

func TestPaidUsageFinalErrorSaysWhenThePlanComesBack(t *testing.T) {
	h := newHarness(t, Config{}, accts("a")...)
	h.r.state.NoteQuota("a", paidUsageReading(h.now, fiveHour(100), paidUsageOn()), h.now, h.now)

	evs := h.run(h.req("m"))
	e := evs[len(evs)-1].Error
	if e == nil || e.Code != llm.CodeQuota || e.Status != 429 || e.ProviderCode != "usage_limit_reached" || e.UsageLimit == nil {
		t.Fatalf("got %+v, want the 429 usage-limit reply", evs[len(evs)-1])
	}
	if want := h.now.Add(3 * time.Hour); !e.QuotaResetsAt.Equal(want) || e.UsageLimit.WindowMinutes != 300 {
		t.Errorf("resets at %v, window %d min; want %v and the 5-hour window", e.QuotaResetsAt, e.UsageLimit.WindowMinutes, want)
	}
	if !strings.Contains(e.Message, "spend_paid_usage") {
		t.Errorf("message = %q, want it to name spend_paid_usage", e.Message)
	}
	h.wantAttempts()
}

func TestPaidUsageRetryableModeSaysWhyNoAccountWasTried(t *testing.T) {
	h := newHarness(t, Config{QuotaResponseMode: QuotaRetryable}, accts("a")...)
	h.r.state.NoteQuota("a", paidUsageReading(h.now, fiveHour(100), paidUsageOn()), h.now, h.now)

	evs := h.run(h.req("m"))
	e := evs[len(evs)-1].Error
	if e == nil || e.Code != llm.CodeQuota || e.Status != 429 || e.ProviderCode != "model_cooldown" {
		t.Fatalf("got %+v, want 429 quota model_cooldown", evs[len(evs)-1])
	}
	if want := `every account for model "m" has its plan limits used up and spend_paid_usage off; try again in 3h0m0s`; e.Message != want {
		t.Errorf("message = %q, want %q", e.Message, want)
	}
	h.wantAttempts()
}

func TestPaidUsageHoldShowsInTheAccountsHealth(t *testing.T) {
	h := newHarness(t, Config{}, accts("a")...)
	h.r.state.NoteQuota("a", paidUsageReading(h.now, fiveHour(100), paidUsageOn()), h.now, h.now)

	got := h.r.state.Health(Account{ID: "a"}, h.now, Hold{})
	if got.State != HealthExhausted || got.Action != ActionAllowPaid || got.Why != paidUsageWhy || got.Until == nil || !got.Until.Equal(h.now.Add(3*time.Hour)) {
		t.Errorf("health = %+v, want exhausted until the reset with action %s", got, ActionAllowPaid)
	}
	if got := h.r.state.Health(Account{ID: "a", SpendPaidUsage: true}, h.now, Hold{}); got.State != HealthOK {
		t.Errorf("health with spend_paid_usage on = %+v, want ok", got)
	}
	h.r.state.NoteQuota("a", paidUsageReading(h.now, fiveHour(100, "opus"), paidUsageOn()), h.now, h.now)
	if got := h.r.state.Health(Account{ID: "a"}, h.now, Hold{}); got.State != HealthOK {
		t.Errorf("health with only one model's window used up = %+v, want ok: the account serves its other models", got)
	}
}

func TestAPaidLimitIsNotAPlanWindow(t *testing.T) {
	h := newHarness(t, Config{Strategy: StrategySoonestReset}, accts("a", "b")...)
	spent := protocol.QuotaLimit{ID: "spend_limit", Paid: true, UsedPercent: pct(100), ResetsAt: h.now.Add(time.Hour).Unix(), WindowSeconds: 30 * 86400}
	h.r.state.NoteQuota("a", paidUsageReading(h.now, fiveHour(40), spent), h.now, h.now)

	if r := h.r.state.rank(&Account{ID: "a"}, "m", h.now); r.FullUntil != nil || r.WindowSeconds != 5*3600 {
		t.Errorf("rank = %+v, want the 5-hour window and nothing full", r)
	}
	if q := h.r.state.quotaLeft("a", "m", h.now); q == nil || q.Label != "five_hour" || q.LeftPercent != 60 {
		t.Errorf("quota left = %+v, want the 5-hour window at 60%%", q)
	}
	if order, left := paidPlan(h, "m"); !slices.Contains(order, "a") {
		t.Errorf("order = %v, left out %+v; want a: its plan has room", order, left["a"])
	}
}

func TestPaidUsageReadsAnAccountWithoutReplyReadingsSoonerOnceUsed(t *testing.T) {
	h := newHarness(t, Config{}, extAccts("a", "x")...)
	rd := &fakeReadings{read: func(string) (*protocol.Quota, *llm.Error) {
		return paidUsageReading(h.now, fiveHour(90), paidUsageOn()), nil
	}}
	h.r.UseReadings(rd)
	h.r.Refresh(context.Background())
	h.now = h.now.Add(paidReadEvery)
	h.r.Refresh(context.Background())
	if len(rd.calls) != 1 {
		t.Fatalf("readings = %v, want one: nothing was served since the first", rd.calls)
	}
	h.runOK("m")
	h.now = h.now.Add(paidReadEvery)
	h.r.Refresh(context.Background())
	if len(rd.calls) != 2 {
		t.Fatalf("readings = %v, want a read again a minute after it served a request while paid usage is open", rd.calls)
	}

	h.r.state.NoteReplyQuota("a", paidUsageReading(h.now, fiveHour(90), paidUsageOn()), h.now, h.now)
	h.runOK("m")
	h.now = h.now.Add(paidReadEvery)
	h.r.Refresh(context.Background())
	if len(rd.calls) != 2 {
		t.Errorf("readings = %v, want none: its replies already carry readings", rd.calls)
	}

	h.reload(Config{}, Account{ID: "a", Extension: "x", SpendPaidUsage: true})
	h.r.state.NoteQuota("a", paidUsageReading(h.now, fiveHour(90), paidUsageOn()), h.now, h.now)
	h.runOK("m")
	h.now = h.now.Add(paidReadEvery)
	h.r.Refresh(context.Background())
	if len(rd.calls) != 2 {
		t.Errorf("readings = %v, want none sooner: spend_paid_usage is on", rd.calls)
	}
}

func TestPaidUsageHoldNeedsAnOpenExtraLimitAndAUsedUpWindow(t *testing.T) {
	for _, c := range []struct {
		name    string
		reading func(now time.Time) *protocol.Quota
		model   string
		held    bool
	}{
		{"window has room", func(n time.Time) *protocol.Quota { return paidUsageReading(n, fiveHour(60), paidUsageOn()) }, "m", false},
		{"no extra usage limit", func(n time.Time) *protocol.Quota {
			return &protocol.Quota{Limits: []protocol.QuotaLimit{{ID: "five_hour", UsedPercent: pct(100), ResetsAt: n.Add(time.Hour).Unix()}}}
		}, "m", false},
		{"extra usage switched off", func(n time.Time) *protocol.Quota {
			return paidUsageReading(n, fiveHour(100), protocol.QuotaLimit{ID: "paid", Paid: true, Note: "off"})
		}, "m", false},
		{"extra usage spent to its cap", func(n time.Time) *protocol.Quota {
			e := paidUsageOn()
			e.UsedPercent = pct(100)
			return paidUsageReading(n, fiveHour(100), e)
		}, "m", false},
		{"extra usage without a cap", func(n time.Time) *protocol.Quota {
			return paidUsageReading(n, fiveHour(100), protocol.QuotaLimit{ID: "paid", Paid: true, Unlimited: true})
		}, "m", true},
		{"another model's window is used up", func(n time.Time) *protocol.Quota {
			return paidUsageReading(n, fiveHour(100, "opus"), paidUsageOn())
		}, "sonnet", false},
		{"this model's window is used up", func(n time.Time) *protocol.Quota {
			return paidUsageReading(n, fiveHour(100, "opus"), paidUsageOn())
		}, "opus", true},
		{"a used-up feature window", func(n time.Time) *protocol.Quota {
			w := fiveHour(100)
			w.Feature = true
			return paidUsageReading(n, w, paidUsageOn())
		}, "m", false},
		{"the window already reset", func(n time.Time) *protocol.Quota {
			q := paidUsageReading(n, fiveHour(100), paidUsageOn())
			q.Limits[0].ResetsAt = n.Add(-time.Minute).Unix()
			return q
		}, "m", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := newHarness(t, Config{}, accts("a")...)
			h.r.state.NoteQuota("a", c.reading(h.now), h.now, h.now)
			_, left := paidPlan(h, c.model)
			if got := left["a"].Reason == LeftPaidUsage; got != c.held {
				t.Errorf("held for extra usage = %v, want %v (left out %+v)", got, c.held, left["a"])
			}
		})
	}
}

func TestPaidUsageHoldEndsWhenTheWindowResets(t *testing.T) {
	h := newHarness(t, Config{}, accts("a")...)
	h.r.state.NoteQuota("a", paidUsageReading(h.now, fiveHour(100), paidUsageOn()), h.now, h.now)
	if _, left := paidPlan(h, "m"); left["a"].Reason != LeftPaidUsage {
		t.Fatalf("a not held: %+v", left["a"])
	}
	h.now = h.now.Add(3*time.Hour + time.Minute)
	if order, _ := paidPlan(h, "m"); !slices.Equal(order, []string{"a"}) {
		t.Errorf("order after the reset = %v, want a", order)
	}
}
