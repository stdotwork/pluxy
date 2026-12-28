package route

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

func checkedHarness(t *testing.T, read func(now time.Time) *protocol.Quota) (*harness, *fakeReadings) {
	t.Helper()
	h := newHarness(t, Config{Strategy: StrategySoonestReset}, accts("a")...)
	rd := &fakeReadings{}
	rd.read = func(id string) (*protocol.Quota, *llm.Error) {
		q := read(h.now)
		h.r.state.NoteQuota(id, q, h.now, h.now)
		return q, nil
	}
	h.r.UseReadings(rd)
	return h, rd
}

func TestAReplyReadingReplacesOnlyTheLimitsItShows(t *testing.T) {
	h := newHarness(t, Config{}, accts("a")...)
	s := h.r.state
	checked := h.now
	s.NoteQuota("a", &protocol.Quota{Plan: "Pro", PlanTier: "20", Raw: []byte(`{"usage":{}}`), Limits: []protocol.QuotaLimit{
		{ID: "five_hour", UsedPercent: pct(10), ResetsAt: h.now.Add(time.Hour).Unix()},
		{ID: "weekly", UsedPercent: pct(5), ResetsAt: h.now.Add(day).Unix()},
		{ID: "reset_credits", Remaining: pct(2)},
	}}, checked, checked)

	at := h.now.Add(time.Minute)
	r, _, changed := s.NoteReplyQuota("a", &protocol.Quota{Limits: []protocol.QuotaLimit{
		{ID: "five_hour", UsedPercent: pct(12), ResetsAt: h.now.Add(time.Hour).Unix()},
	}}, at, at)
	if !changed || r.Source != SourceReply || !r.At.Equal(at) || !r.Checked.Equal(checked) {
		t.Fatalf("reading = %+v changed %v, want a changed reply reading at %v keeping the check's time", r, changed, at)
	}
	last, _ := s.LastQuota("a")
	ids := []string{}
	for _, l := range last.Quota.Limits {
		ids = append(ids, l.ID)
	}
	if len(last.Quota.Raw) != 0 {
		t.Errorf("merged reading keeps the check's raw reply %s, which no longer matches its limits", last.Quota.Raw)
	}
	if last.Quota.Plan != "Pro" || last.Quota.PlanTier != "20" || !slices.Equal(ids, []string{"five_hour", "weekly", "reset_credits"}) ||
		*last.Quota.Limits[0].UsedPercent != 12 || *last.Quota.Limits[1].UsedPercent != 5 {
		t.Fatalf("last reading = %+v, want the plan and the other limits kept and five_hour at 12%%", last.Quota)
	}

	if _, _, changed := s.NoteReplyQuota("a", &protocol.Quota{Limits: []protocol.QuotaLimit{
		{ID: "five_hour", UsedPercent: pct(12), ResetsAt: h.now.Add(time.Hour).Unix()},
	}}, at.Add(time.Second), at.Add(time.Second)); changed {
		t.Error("the same values again counted as a change")
	}
}

func TestAReplyReadBeforeTheLastReadingLeavesIt(t *testing.T) {
	h := newHarness(t, Config{}, accts("a")...)
	s := h.r.state
	read := h.now
	checked := read.Add(10 * time.Second)
	s.NoteQuota("a", windows(checked, 30, time.Hour, 5, day), checked, checked)
	arrived := checked.Add(10 * time.Second)
	if _, kept, changed := s.NoteReplyQuota("a", windows(read, 95, time.Hour, 5, day), read, arrived); kept || changed {
		t.Errorf("a reply read before the last reading was kept %v, changed %v; want neither", kept, changed)
	}
	if last, _ := s.LastQuota("a"); last.Source != SourceCheck || !last.At.Equal(checked) || *last.Quota.Limits[0].UsedPercent != 30 {
		t.Fatalf("last reading = %v%% from a %s at %v, want the check's 30%% at %v", *last.Quota.Limits[0].UsedPercent, last.Source, last.At, checked)
	}

	later := arrived.Add(time.Minute)
	r, kept, changed := s.NoteReplyQuota("a", windows(checked, 40, time.Hour, 5, day), later, later.Add(time.Minute))
	if !kept || !changed || !r.At.Equal(later) || *r.Quota.Limits[0].UsedPercent != 40 {
		t.Fatalf("a reply read after the check = %v%% at %v, kept %v, changed %v; want 40%% kept at its read time %v", *r.Quota.Limits[0].UsedPercent, r.At, kept, changed, later)
	}
}

func TestAReplyReadingEndsAQuotaBlockItShowsRoomFor(t *testing.T) {
	h := newHarness(t, Config{}, accts("a", "b")...)
	h.on("a", quotaOut(3*time.Hour))
	h.runOK("m")
	if got := h.healthOf("a"); got.State != HealthExhausted {
		t.Fatalf("a = %+v, want exhausted", got)
	}
	h.now = h.now.Add(time.Minute)
	h.r.state.NoteReplyQuota("a", windows(h.now, 20, time.Hour, 10, day), h.now, h.now)
	if got := h.healthOf("a"); got.State != HealthOK {
		t.Fatalf("a after a reply showing room = %+v, want ok", got)
	}
}

func TestAFullPaidLimitDoesNotKeepAQuotaBlock(t *testing.T) {
	h := newHarness(t, Config{}, accts("a", "b")...)
	h.on("a", quotaOut(3*time.Hour))
	h.runOK("m")
	h.now = h.now.Add(time.Minute)
	q := windows(h.now, 20, time.Hour, 10, day)
	q.Limits = append(q.Limits, protocol.QuotaLimit{ID: "spend_limit", Paid: true, UsedPercent: pct(100), ResetsAt: h.now.Add(10 * day).Unix()})
	h.r.state.NoteReplyQuota("a", q, h.now, h.now)
	if got := h.healthOf("a"); got.State != HealthOK {
		t.Fatalf("a after a reply showing plan room and a spent paid limit = %+v, want ok", got)
	}
}

func TestAReplyReadBeforeAQuotaBlockLeavesIt(t *testing.T) {
	h := newHarness(t, Config{}, accts("a", "b")...)
	read := h.now
	h.now = h.now.Add(20 * time.Second)
	h.on("a", quotaOut(3*time.Hour))
	h.runOK("m")
	h.now = h.now.Add(20 * time.Second)
	h.r.state.NoteReplyQuota("a", windows(read, 20, time.Hour, 10, day), read, h.now)
	if got := h.healthOf("a"); got.State != HealthExhausted {
		t.Fatalf("a after a reply read before its block = %+v, want still exhausted", got)
	}
}

func TestRepliesKeepAReadingFreshWithoutReads(t *testing.T) {
	h, rd := checkedHarness(t, func(now time.Time) *protocol.Quota { return windows(now, 10, 4*time.Hour, 5, 5*day) })
	h.r.Refresh(context.Background())
	if len(rd.calls) != 1 {
		t.Fatalf("reads at start = %v, want one", rd.calls)
	}
	for range 10 {
		h.now = h.now.Add(defaultQuotaRefresh / 2)
		h.r.state.NoteReplyQuota("a", &protocol.Quota{Limits: []protocol.QuotaLimit{
			{ID: "five_hour", UsedPercent: pct(20), ResetsAt: h.now.Add(4 * time.Hour).Unix()},
		}}, h.now, h.now)
		h.r.Refresh(context.Background())
	}
	if len(rd.calls) != 1 {
		t.Fatalf("reads while replies kept the reading fresh = %v, want none after the first", rd.calls)
	}
	h.now = h.now.Add(defaultQuotaRefresh)
	h.r.Refresh(context.Background())
	if len(rd.calls) != 2 {
		t.Fatalf("reads once replies stopped for the refresh interval = %v, want one more", rd.calls)
	}
}

func TestAReadingIsCheckedOnceAtItsWindowsReset(t *testing.T) {
	reset := 10 * time.Minute
	var start time.Time
	h, rd := checkedHarness(t, func(now time.Time) *protocol.Quota {
		return windows(start, 99, reset, 5, 5*day)
	})
	start = h.now
	h.r.Refresh(context.Background())
	for h.now.Before(start.Add(reset + resetSettle)) {
		h.now = h.now.Add(10 * time.Second)
		h.r.Refresh(context.Background())
		if due := !h.now.Before(start.Add(reset + resetSettle)); !due && len(rd.calls) != 1 {
			t.Fatalf("reads at %v before the reset = %v, want only the first", h.now.Sub(start), rd.calls)
		}
	}
	if len(rd.calls) != 2 {
		t.Fatalf("reads at the reset = %v, want one more", rd.calls)
	}
	for range 30 {
		h.now = h.now.Add(10 * time.Second)
		h.r.Refresh(context.Background())
	}
	if len(rd.calls) != 2 {
		t.Fatalf("reads after the reset's check = %v, want no more", rd.calls)
	}
}

func TestPlanIsCheckedAgainWhenOnlyRepliesWereRead(t *testing.T) {
	h, rd := checkedHarness(t, func(now time.Time) *protocol.Quota { return windows(now, 10, 4*time.Hour, 5, 5*day) })
	h.r.Refresh(context.Background())
	for range 2 * checkedEvery * 2 {
		h.now = h.now.Add(defaultQuotaRefresh / 2)
		h.r.state.NoteReplyQuota("a", &protocol.Quota{Limits: []protocol.QuotaLimit{
			{ID: "five_hour", UsedPercent: pct(20), ResetsAt: h.now.Add(4 * time.Hour).Unix()},
		}}, h.now, h.now)
		h.r.Refresh(context.Background())
	}
	if len(rd.calls) != 3 {
		t.Fatalf("reads over %d refresh intervals of replies = %v, want the first and one per %d intervals", 2*checkedEvery, rd.calls, checkedEvery)
	}
}

func TestRestoredReadingsNeedNoReadAtStart(t *testing.T) {
	h, rd := checkedHarness(t, func(now time.Time) *protocol.Quota { return windows(now, 10, 4*time.Hour, 5, 5*day) })
	h.r.state.RestoreReadings(map[string]QuotaReading{"a": {At: h.now.Add(-time.Minute), Checked: h.now.Add(-time.Hour), Source: SourceReply,
		Quota: windows(h.now, 30, 4*time.Hour, 5, 5*day)}})
	h.r.Refresh(context.Background())
	if len(rd.calls) != 0 {
		t.Fatalf("reads at start with a fresh kept reading = %v, want none", rd.calls)
	}
	if r, ok := h.r.state.LastQuota("a"); !ok || r.Source != SourceReply || *r.Quota.Limits[0].UsedPercent != 30 {
		t.Fatalf("last reading = %+v, want the kept one", r)
	}
	h.r.state.RestoreReadings(map[string]QuotaReading{"a": {At: h.now, Quota: windows(h.now, 99, time.Hour, 5, day)}})
	if r, _ := h.r.state.LastQuota("a"); *r.Quota.Limits[0].UsedPercent != 30 {
		t.Fatalf("a second restore replaced a reading core holds: %+v", r.Quota)
	}
}

func TestARestoredBlockIsCheckedAtStartThoughTheRestoredReadingIsFresh(t *testing.T) {
	h, rd := checkedHarness(t, func(now time.Time) *protocol.Quota { return windows(now, 20, 4*time.Hour, 5, 5*day) })
	h.r.state.RestoreReadings(map[string]QuotaReading{"a": {At: h.now.Add(-time.Minute), Checked: h.now.Add(-time.Minute), Source: SourceReply,
		Quota: windows(h.now, 20, 4*time.Hour, 5, 5*day)}})
	h.r.state.Load([]SavedBlock{{Account: "a", Scope: scopeCredential, Kind: blockQuota, Until: h.now.Add(3 * time.Hour), Source: SourceProvider}}, h.now, nil)
	h.r.Refresh(context.Background())
	if len(rd.calls) != 0 {
		t.Fatalf("reads by the refresh = %v, want none: the restored reading is fresh", rd.calls)
	}
	h.r.Check(context.Background())
	if !slices.Equal(rd.calls, []string{"a"}) {
		t.Fatalf("reads by the first check = %v, want one of a", rd.calls)
	}
	if got := h.healthOf("a"); got.State != HealthOK {
		t.Fatalf("a after the provider showed room = %+v, want ok", got)
	}
}

func TestARefreshLeavesAReadingNewerThanItsAsk(t *testing.T) {
	s, now := NewState(), time.Unix(1_800_000_000, 0)
	check := &protocol.Quota{Limits: []protocol.QuotaLimit{{ID: "five_hour", UsedPercent: pct(10), ResetsAt: now.Add(time.Hour).Unix()}}}
	asked := now
	s.NoteQuota("a", check, asked, now.Add(time.Second))
	reply := now.Add(2 * time.Second)
	s.NoteReplyQuota("a", &protocol.Quota{Limits: []protocol.QuotaLimit{{ID: "five_hour", UsedPercent: pct(90), ResetsAt: now.Add(time.Hour).Unix()}}}, reply, reply)
	s.noteReading(&Account{ID: "a"}, check, nil, asked, now.Add(3*time.Second))
	s.mu.Lock()
	r, routable := s.routable("a")
	s.mu.Unlock()
	if !routable || !r.At.Equal(reply) || *r.Quota.Limits[0].UsedPercent != 90 {
		t.Errorf("reading after the refresh = %+v (routable %v), want the reply's from %v", r, routable, reply)
	}
}

func TestAReplyReadingKeepsTheChecksResetsAndSeesNewOnes(t *testing.T) {
	h := newHarness(t, Config{}, accts("a")...)
	s := h.r.state
	checked := h.now
	checkedResets := []protocol.QuotaReset{{ID: "r1", Usable: true, Clears: []string{"five_hour"}}}
	s.NoteQuota("a", &protocol.Quota{Limits: []protocol.QuotaLimit{{ID: "five_hour", UsedPercent: pct(10)}}, Resets: checkedResets}, checked, checked)
	checkedResets[0].Clears[0] = "changed"

	at := h.now.Add(time.Minute)
	if _, _, changed := s.NoteReplyQuota("a", &protocol.Quota{Limits: []protocol.QuotaLimit{{ID: "five_hour", UsedPercent: pct(10)}}}, at, at); changed {
		t.Error("a reply that showed no resets counted as a change")
	}
	last, _ := s.LastQuota("a")
	if len(last.Quota.Resets) != 1 || last.Quota.Resets[0].ID != "r1" || last.Quota.Resets[0].Clears[0] != "five_hour" {
		t.Fatalf("resets = %+v, want the check's r1 kept and not shared with the caller's slice", last.Quota.Resets)
	}

	next := at.Add(time.Minute)
	s.NoteQuota("a", &protocol.Quota{Limits: []protocol.QuotaLimit{{ID: "five_hour", UsedPercent: pct(10)}}, Resets: nil}, next, next)
	if last, _ := s.LastQuota("a"); len(last.Quota.Resets) != 0 {
		t.Errorf("resets = %+v, want none after a check that listed none", last.Quota.Resets)
	}
}

func TestSameQuotaSeesAResetSpent(t *testing.T) {
	a := &protocol.Quota{Resets: []protocol.QuotaReset{{ID: "r1", Usable: true}, {ID: "r2", Usable: true}}}
	b := &protocol.Quota{Resets: []protocol.QuotaReset{{ID: "r2", Usable: true}}}
	if sameQuota(a, b) || !sameQuota(a, a) {
		t.Error("sameQuota did not tell a reading with a reset fewer from the one before")
	}
}

func TestAReplyChangesWhichRequestsALimitCovers(t *testing.T) {
	s := NewState()
	now := time.Unix(1_800_000_000, 0)
	reply := func(l protocol.QuotaLimit, wantChange bool) {
		t.Helper()
		now = now.Add(time.Second)
		l.ID, l.UsedPercent = "five_hour", pct(42)
		q := &protocol.Quota{Limits: []protocol.QuotaLimit{l}}
		if _, kept, changed := s.NoteReplyQuota("a", q, now, now); !kept || changed != wantChange {
			t.Errorf("limit %+v: kept %v, changed %v, want kept and changed %v", l, kept, changed, wantChange)
		}
	}
	reply(protocol.QuotaLimit{Models: []string{"m"}}, true)
	reply(protocol.QuotaLimit{Models: []string{"n"}}, true)
	reply(protocol.QuotaLimit{Models: []string{"n"}}, false)
	reply(protocol.QuotaLimit{}, true)
	reply(protocol.QuotaLimit{Models: []string{}}, false)
	reply(protocol.QuotaLimit{Feature: true}, true)
	reply(protocol.QuotaLimit{}, true)
	reply(protocol.QuotaLimit{Paid: true}, true)
	reply(protocol.QuotaLimit{Paid: true}, false)
}
