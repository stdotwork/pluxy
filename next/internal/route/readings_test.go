package route

import (
	"context"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

func modelWindow(now time.Time, used float64, reset time.Duration, models ...string) protocol.QuotaLimit {
	return protocol.QuotaLimit{ID: "weekly_model", UsedPercent: pct(used), ResetsAt: now.Add(reset).Unix(), WindowSeconds: int64(week / time.Second), Models: models}
}

func withLimits(q *protocol.Quota, more ...protocol.QuotaLimit) *protocol.Quota {
	q.Limits = append(q.Limits, more...)
	return q
}

func TestSoonestResetSeesTheRequestedModelsOwnWindow(t *testing.T) {
	reads := map[string]func(time.Time) *protocol.Quota{
		"a": func(now time.Time) *protocol.Quota {
			return withLimits(weeklyReading(now, 5*day), modelWindow(now, 30, day, "big"))
		},
		"b": weeklyIn(2 * day),
	}
	h, _ := soonestHarness(t, reads, Config{}, accts("a", "b")...)
	wantOrder(t, planOrder(h, "big"), "a", "b")
	wantOrder(t, planOrder(h, "small"), "b", "a")
	p := h.r.Plan(context.Background(), PlanRequest{Model: "big"})
	if r := p.Order[0].Rank; r == nil || r.Reset == nil || !r.Reset.Equal(h.now.Add(day).UTC().Round(time.Hour)) {
		t.Fatalf("a's rank for big = %+v, want its model window's reset", r)
	}

	reads["a"] = func(now time.Time) *protocol.Quota {
		return withLimits(weeklyReading(now, 5*day), modelWindow(now, 100, day, "big"))
	}
	h.now = h.now.Add(defaultQuotaRefresh)
	h.r.Refresh(context.Background())
	wantOrder(t, planOrder(h, "big"), "b", "a")
	wantOrder(t, planOrder(h, "small"), "b", "a")
	if r := h.r.Plan(context.Background(), PlanRequest{Model: "big"}).Order[1].Rank; r == nil || r.FullUntil == nil {
		t.Fatalf("a's rank for big = %+v, want full until its model window resets", r)
	}
	if r := h.r.Plan(context.Background(), PlanRequest{Model: "small"}).Order[1].Rank; r == nil || r.FullUntil != nil {
		t.Fatalf("a's rank for small = %+v, want not full: the used-up window is big's alone", r)
	}
}

func TestRoundRobinIsNoLongerTheDefault(t *testing.T) {
	h := newHarness(t, Config{}, accts("a")...)
	if h.r.picker.strategy != StrategySoonestReset {
		t.Fatalf("default strategy = %q, want %q", h.r.picker.strategy, StrategySoonestReset)
	}
}

func TestAQuotaRefreshWithRoomEndsAStaleBlock(t *testing.T) {
	reads := map[string]func(time.Time) *protocol.Quota{"a": weeklyIn(2 * day), "b": weeklyIn(5 * day)}
	h, _ := soonestHarness(t, reads, Config{}, accts("a", "b")...)
	h.on("a", quotaOut(3*time.Hour))
	h.runOK("m")
	h.wantAttempts("a", "b")
	if got := h.healthOf("a"); got.State != HealthExhausted {
		t.Fatalf("a = %+v, want exhausted", got)
	}
	h.now = h.now.Add(defaultQuotaRefresh)
	h.r.Refresh(context.Background())
	if got := h.healthOf("a"); got.State != HealthOK {
		t.Fatalf("a after a usage reading with room = %+v, want ok", got)
	}
}

func TestARoundRobinRefreshEndsAStaleBlock(t *testing.T) {
	h := newHarness(t, Config{Strategy: StrategyRoundRobin}, accts("a", "b")...)
	h.r.UseReadings(&fakeReadings{read: func(string) (*protocol.Quota, *llm.Error) { return weeklyReading(h.now, 2*day), nil }})
	h.on("a", quotaOut(3*time.Hour))
	h.runOK("m")
	h.wantAttempts("a", "b")
	if got := h.healthOf("a"); got.State != HealthExhausted {
		t.Fatalf("a = %+v, want exhausted", got)
	}
	h.r.Refresh(context.Background())
	if got := h.healthOf("a"); got.State != HealthOK {
		t.Fatalf("a after a round-robin refresh read room = %+v, want ok", got)
	}
}

func TestAReadingTakenForThePanelEndsAStaleBlock(t *testing.T) {
	h := newHarness(t, Config{}, accts("a", "b")...)
	h.on("a", quotaOut(3*time.Hour), ok())
	h.runOK("m")
	asked := h.now
	h.now = h.now.Add(time.Minute)
	h.r.state.NoteQuota("a", windows(h.now, 100, 2*time.Hour, 10, day), asked, h.now)
	got := h.healthOf("a")
	if got.State != HealthExhausted || got.Until == nil || !got.Until.Equal(h.now.Add(2*time.Hour)) {
		t.Fatalf("a after a reading that shows the window used up = %+v, want exhausted until the window's own reset", got)
	}
	h.r.state.NoteQuota("a", room(h.now), h.now, h.now)
	if got := h.healthOf("a"); got.State != HealthOK {
		t.Fatalf("a after a reading with room = %+v, want ok", got)
	}
}

func TestAReadingAskedBeforeTheBlockLeavesIt(t *testing.T) {
	h := newHarness(t, Config{}, accts("a", "b")...)
	asked := h.now
	h.now = h.now.Add(time.Second)
	h.on("a", quotaOut(3*time.Hour))
	h.runOK("m")
	h.r.state.NoteQuota("a", room(h.now), asked, h.now)
	if got := h.healthOf("a"); got.State != HealthExhausted {
		t.Fatalf("a after a reading asked before its block = %+v, want still exhausted", got)
	}
}

func TestAReadingLeavesShortBlocksAndOtherKinds(t *testing.T) {
	h := newHarness(t, Config{}, accts("a", "b", "c")...)
	h.on("a", rateLimited(5*time.Minute))
	h.on("b", fail(llm.Error{Code: llm.CodePermission, Status: 403, Retryable: true, Scope: llm.ScopeModel, Message: "no"}))
	h.runOK("m")
	h.runOK("m")
	h.now = h.now.Add(time.Second)
	for _, id := range []string{"a", "b"} {
		h.r.state.NoteQuota(id, room(h.now), h.now, h.now)
		if got := h.healthOf(id); got.State != HealthCooling {
			t.Fatalf("%s after a reading with room = %+v, want still cooling", id, got)
		}
	}
}

func TestAnAccountWhoseSettingsChangedIsReadAgainAtOnce(t *testing.T) {
	reads := map[string]func(time.Time) *protocol.Quota{"a": weeklyIn(5 * day), "b": weeklyIn(2 * day)}
	h, rd := soonestHarness(t, reads, Config{}, accts("a", "b")...)
	wantOrder(t, planOrder(h, "m"), "b", "a")
	reads["a"] = weeklyIn(day)
	h.reload(Config{Strategy: StrategySoonestReset}, withSettings(Account{ID: "a"}, `{"changed": true}`), Account{ID: "b"})
	h.r.UseReadings(rd)
	h.now = h.now.Add(time.Minute)
	h.r.Refresh(context.Background())
	wantOrder(t, planOrder(h, "m"), "a", "b")
}

func TestAReadingLeavesALongRateLimit(t *testing.T) {
	h := newHarness(t, Config{}, accts("a", "b")...)
	h.on("a", rateLimited(time.Hour))
	h.runOK("m")
	h.now = h.now.Add(time.Second)
	h.r.state.NoteQuota("a", room(h.now), h.now, h.now)
	if got := h.healthOf("a"); got.State != HealthCooling {
		t.Fatalf("a after a usage reading with room = %+v, want still rate limited: a usage window says nothing of a rate limit", got)
	}
}

func TestAReadingWithNoWindowForTheBlockLeavesIt(t *testing.T) {
	h := newHarness(t, Config{}, accts("a", "b")...)
	h.on("a", quotaOut(3*time.Hour))
	h.runOK("m")
	h.now = h.now.Add(time.Second)
	credits := &protocol.Quota{Limits: []protocol.QuotaLimit{{ID: "credits", Remaining: pct(0), Unit: "credits"}}}
	h.r.state.NoteQuota("a", credits, h.now, h.now)
	if got := h.healthOf("a"); got.State != HealthExhausted {
		t.Fatalf("a after a reading with no usage window = %+v, want still exhausted", got)
	}
	h.now = h.now.Add(defaultCheckEvery)
	rd := &fakeReadings{read: func(string) (*protocol.Quota, *llm.Error) { return credits, nil }}
	h.r.UseReadings(rd)
	h.r.Check(context.Background())
	if len(rd.calls) != 1 {
		t.Fatalf("readings = %v, want a's check", rd.calls)
	}
	if got := h.healthOf("a"); got.State != HealthExhausted {
		t.Fatalf("a after a check whose reading has no usage window = %+v, want still exhausted", got)
	}
}
