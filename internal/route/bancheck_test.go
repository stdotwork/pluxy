package route

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

func closed() script {
	return fail(llm.Error{Code: llm.CodeAccountClosed, Status: 403, Retryable: true, Scope: llm.ScopeCredential, Message: "Your account has been suspended."})
}

func bannedHarness(t *testing.T, read func(id string) (*protocol.Quota, *llm.Error)) (*harness, *fakeReadings) {
	t.Helper()
	h := newHarness(t, Config{Strategy: StrategyFillFirst}, accts("a", "b")...)
	rd := &fakeReadings{read: read}
	h.r.UseReadings(rd)
	h.on("a", closed())
	h.takeOut("m")
	h.wantAttempts("a", "b", "a", "b", "a", "b")
	if got := h.healthOf("a"); got.State != HealthBanned {
		t.Fatalf("a = %+v, want banned", got)
	}
	return h, rd
}

func (h *harness) takeOutOnFirstFailure() { h.r.state.takeOutAfter = 1 }

func (h *harness) takeOut(model string) {
	h.t.Helper()
	for range h.r.state.takeOutAfter {
		h.run(h.req(model))
	}
}

const (
	banCheckFirst  = time.Hour
	banLevelMemory = 24 * time.Hour
)

func room(now time.Time) *protocol.Quota { return windows(now, 10, time.Hour, 10, day) }

func wantNextCheck(t *testing.T, h *harness, id string, after time.Duration) {
	t.Helper()
	got := h.healthOf(id)
	if got.State != HealthBanned || got.NextCheck == nil || !got.NextCheck.Equal(h.now.Add(after)) {
		t.Fatalf("%s = %+v, want banned with its next check in %v", id, got, after)
	}
}

func TestAClosedAccountIsCheckedAfterAnHourAndComesBackWhenItsReadingWorks(t *testing.T) {
	var h *harness
	h, rd := bannedHarness(t, func(string) (*protocol.Quota, *llm.Error) { return room(h.now), nil })
	h.now = h.now.Add(banCheckFirst - time.Second)
	h.r.Check(context.Background())
	if len(rd.calls) != 0 {
		t.Fatalf("readings before the hour = %v, want none", rd.calls)
	}
	h.now = h.now.Add(time.Second)
	h.r.Check(context.Background())
	if !slices.Equal(rd.calls, []string{"a"}) {
		t.Fatalf("readings at the hour = %v, want a's", rd.calls)
	}
	if got := h.healthOf("a"); got.State != HealthOK {
		t.Fatalf("a after a reading that worked = %+v, want ok", got)
	}
	h.attempts = nil
	h.on("a", ok())
	h.runOK("m")
	h.wantAttempts("a")
}

func TestAClosedAccountWhoseReadingIsRefusedWaitsTwiceAsLong(t *testing.T) {
	h, rd := bannedHarness(t, func(string) (*protocol.Quota, *llm.Error) {
		return nil, &llm.Error{Code: llm.CodeAccountClosed, Status: 403, Message: "suspended"}
	})
	next := banCheckFirst
	if got := h.r.state.banCheckAfter(outProvider, 0); got != next {
		t.Fatalf("first check after %v, want an hour with the default check interval", got)
	}
	for _, wait := range []time.Duration{2 * time.Hour, 4 * time.Hour, 8 * time.Hour, 16 * time.Hour, 24 * time.Hour, 24 * time.Hour} {
		h.now = h.now.Add(next)
		h.r.Check(context.Background())
		wantNextCheck(t, h, "a", wait)
		next = wait
	}
	if len(rd.calls) != 6 {
		t.Fatalf("readings = %v, want one per check", rd.calls)
	}
}

func TestAClosedAccountWithoutReadingsIsLetTryOneRequest(t *testing.T) {
	h, rd := bannedHarness(t, nil)
	h.now = h.now.Add(banCheckFirst)
	h.r.Check(context.Background())
	if !slices.Equal(rd.calls, []string{"a"}) {
		t.Fatalf("readings = %v, want a's", rd.calls)
	}
	if got := h.healthOf("a"); got.State != HealthBanned || got.NextCheck != nil {
		t.Fatalf("a while it may try = %+v, want banned with no next check", got)
	}

	h.attempts = nil
	h.on("a", closed())
	h.runOK("m")
	h.wantAttempts("a", "b")
	wantNextCheck(t, h, "a", 2*banCheckFirst)

	h.attempts = nil
	h.runOK("m")
	h.wantAttempts("b")

	h.now = h.now.Add(2 * banCheckFirst)
	h.r.Check(context.Background())
	h.attempts = nil
	h.on("a", ok())
	h.runOK("m")
	h.wantAttempts("a")
	if got := h.healthOf("a"); got.State != HealthOK {
		t.Fatalf("a after its try worked = %+v, want ok", got)
	}
	h.attempts = nil
	h.runOK("m")
	h.wantAttempts("a")
}

func TestAnAccountClosedAgainSoonAfterComingBackWaitsLonger(t *testing.T) {
	var h *harness
	h, _ = bannedHarness(t, func(string) (*protocol.Quota, *llm.Error) { return room(h.now), nil })
	h.now = h.now.Add(banCheckFirst)
	h.r.Check(context.Background())
	h.on("a", closed())
	h.takeOut("m")
	wantNextCheck(t, h, "a", 2*banCheckFirst)

	h.now = h.now.Add(2 * banCheckFirst)
	h.r.Check(context.Background())
	h.now = h.now.Add(banLevelMemory + time.Second)
	h.on("a", closed())
	h.takeOut("m")
	wantNextCheck(t, h, "a", banCheckFirst)
}

func TestEachTimeAnAccountIsClosedAgainSoonItWaitsTwiceAsLong(t *testing.T) {
	h, _ := bannedHarness(t, nil)
	wait := time.Duration(banCheckFirst)
	for range 3 {
		h.now = h.now.Add(wait)
		h.on("a", ok(), closed())
		h.runOK("m")
		if h.r.state.IsBanned("a") {
			t.Fatal("a request that worked left the account out")
		}
		h.takeOut("m")
		wait *= 2
		wantNextCheck(t, h, "a", wait)
	}
}

func TestADueBanWhoseProviderIsStoppedIsTriedByTheNextRequest(t *testing.T) {
	h := newHarness(t, Config{}, extAccts("a", "x")...)
	rd := &fakeReadings{read: func(string) (*protocol.Quota, *llm.Error) { return room(h.now), nil }}
	h.r.UseReadings(rd)
	rs := &runningSet{on: map[string]bool{"x": true}}
	h.r.UseHold(rs.hold)
	h.on("a", closed())
	h.takeOut("m")
	rs.on["x"] = false
	h.now = h.now.Add(2 * banCheckFirst)
	h.r.Check(context.Background())
	if len(rd.calls) != 0 {
		t.Fatalf("readings = %v, want none: a's provider is stopped and no request wanted a", rd.calls)
	}
	h.attempts = nil
	h.on("a", ok())
	h.runOK("m")
	h.wantAttempts("a")
	if len(rd.calls) != 0 {
		t.Fatalf("readings = %v, want none: the request tried a itself", rd.calls)
	}
	if got := h.healthOf("a"); got.State != HealthOK {
		t.Fatalf("a = %+v, want ok", got)
	}
}

func TestABanNotYetDueKeepsTheRequestAway(t *testing.T) {
	h, _ := bannedHarness(t, nil)
	h.now = h.now.Add(banCheckFirst - time.Second)
	h.attempts = nil
	h.on("a", ok())
	h.runOK("m")
	h.wantAttempts("b")
}

func TestABanKeepsItsScheduleAcrossARestart(t *testing.T) {
	h, _ := bannedHarness(t, func(string) (*protocol.Quota, *llm.Error) {
		return nil, &llm.Error{Code: llm.CodeAccountClosed, Message: "suspended"}
	})
	h.now = h.now.Add(banCheckFirst)
	h.r.Check(context.Background())
	saved := h.r.state.SavedBans()
	if len(saved) != 1 || saved[0].Checks != 1 || saved[0].NextCheck == nil || !saved[0].NextCheck.Equal(h.now.Add(2*banCheckFirst).UTC()) {
		t.Fatalf("saved bans = %+v, want a's with one failed check and the next in two hours", saved)
	}

	h2 := newHarness(t, Config{}, accts("a", "b")...)
	h2.now = h.now.Add(time.Minute)
	h2.r.state.LoadBans(saved, h2.now, nil)
	wantNextCheck(t, h2, "a", 2*banCheckFirst-time.Minute)

	old := []SavedBan{{Account: "a", Why: "suspended", At: h.now}}
	h3 := newHarness(t, Config{}, accts("a", "b")...)
	h3.r.state.LoadBans(old, h3.now, nil)
	wantNextCheck(t, h3, "a", 0)
}

func TestTurningABannedAccountBackOnForgetsItsChecks(t *testing.T) {
	h, _ := bannedHarness(t, func(string) (*protocol.Quota, *llm.Error) {
		return nil, &llm.Error{Code: llm.CodeAccountClosed, Message: "suspended"}
	})
	h.now = h.now.Add(banCheckFirst)
	h.r.Check(context.Background())
	if !h.r.state.Unban("a") {
		t.Fatal("Unban = false")
	}
	h.on("a", closed())
	h.takeOut("m")
	wantNextCheck(t, h, "a", banCheckFirst)
}

func TestATryThatEndsAfterTheAccountChangedLeavesTheBan(t *testing.T) {
	h, _ := bannedHarness(t, nil)
	h.now = h.now.Add(banCheckFirst)
	h.on("a", ok())
	s := h.r.Generate(context.Background(), h.req("m"))
	if ev := s.Next(); ev.Type != llm.EventResponseStart {
		t.Fatalf("first event = %+v", ev)
	}
	h.reload(Config{Strategy: StrategyFillFirst}, withSettings(Account{ID: "a"}, `{"changed": true}`), Account{ID: "b"})
	for ev := s.Next(); !ev.Terminal(); ev = s.Next() {
	}
	s.Close()
	if got := h.r.state.IsBanned("a") || h.healthOf("a").State == HealthBanned; !got {
		t.Fatalf("a = %+v, want still banned: the try that worked was of the account before its change", h.healthOf("a"))
	}
}

func TestABanWaitingForARequestIsStillTriedAfterARestart(t *testing.T) {
	h, _ := bannedHarness(t, nil)
	h.now = h.now.Add(banCheckFirst)
	h.r.Check(context.Background())
	saved := h.r.state.SavedBans()
	if len(saved) != 1 || saved[0].NextCheck != nil {
		t.Fatalf("saved bans = %+v, want a's with no next check: it waits for a request", saved)
	}
	h2 := newHarness(t, Config{Strategy: StrategyFillFirst}, accts("a", "b")...)
	h2.now = h.now.Add(time.Minute)
	h2.r.state.LoadBans(saved, h2.now, nil)
	h2.on("a", ok())
	h2.runOK("m")
	h2.wantAttempts("a")
}

func TestAClosedAccountWhoseTryIsRateLimitedComesBack(t *testing.T) {
	h, _ := bannedHarness(t, nil)
	h.now = h.now.Add(banCheckFirst)
	h.r.Check(context.Background())
	h.attempts = nil
	h.on("a", rateLimited(time.Minute))
	h.runOK("m")
	h.wantAttempts("a", "b")
	if got := h.healthOf("a"); got.State == HealthBanned {
		t.Fatalf("a after a rate-limited try = %+v, want back in service: the provider took its key", got)
	}
}
