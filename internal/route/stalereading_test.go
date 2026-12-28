package route

import (
	"context"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

type slowReading struct {
	quota  *protocol.Quota
	during func()
}

func (r slowReading) Reading(context.Context, Account) (*protocol.Quota, *llm.Error) {
	r.during()
	return r.quota, nil
}

func TestACheckAskedBeforeAReplyDoesNotOpenPaidUsage(t *testing.T) {
	h := newHarness(t, Config{}, accts("a", "b")...)
	s, asked := h.r.state, h.now
	h.now = h.now.Add(time.Second)
	s.NoteReplyQuota("a", paidUsageReading(h.now, fiveHour(100), paidUsageOn()), h.now, h.now)
	h.now = h.now.Add(time.Second)
	s.NoteQuota("a", paidUsageReading(h.now, fiveHour(99), paidUsageOn()), asked, h.now)
	h.runOK("m")
	h.runOK("m")
	h.wantAttempts("b", "b")
}

func TestAReplyReadDuringACheckDoesNotLoseToIt(t *testing.T) {
	h := newHarness(t, Config{}, accts("a", "b")...)
	s, asked, read := h.r.state, h.now, h.now.Add(time.Second)
	h.now = h.now.Add(2 * time.Second)
	s.NoteQuota("a", paidUsageReading(h.now, fiveHour(99), paidUsageOn()), asked, h.now)
	h.now = h.now.Add(time.Second)
	s.NoteReplyQuota("a", paidUsageReading(h.now, fiveHour(100), paidUsageOn()), read, h.now)
	h.runOK("m")
	h.runOK("m")
	h.wantAttempts("b", "b")
}

func TestACheckAskedBeforeAReplyLeavesTheBlockTheReplyConfirmed(t *testing.T) {
	for name, read := range map[string]func(r *Router){
		"check":   func(r *Router) { r.Check(context.Background()) },
		"refresh": func(r *Router) { r.Refresh(context.Background()) },
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, Config{}, accts("a", "b")...)
			h.on("a", quotaOut(3*time.Hour))
			h.runOK("m")
			reset := h.now.Add(3 * time.Hour)
			h.now = h.now.Add(h.r.state.checkEvery + time.Minute)
			h.r.UseReadings(slowReading{quota: windows(h.now, 40, reset.Sub(h.now), 5, day), during: func() {
				h.now = h.now.Add(time.Second)
				h.r.state.NoteReplyQuota("a", windows(h.now, 100, reset.Sub(h.now), 5, day), h.now, h.now)
				h.now = h.now.Add(time.Second)
			}})
			h.runOK("m")
			read(h.r)
			if got := h.healthOf("a"); got.State != HealthExhausted {
				t.Errorf("a after a check older than the reply that showed no room = %+v, want exhausted", got)
			}
		})
	}
}

func TestACheckAskedBeforeAReplyStillAddsWhatTheReplyDidNotSay(t *testing.T) {
	h := newHarness(t, Config{}, accts("a")...)
	s, asked := h.r.state, h.now
	reply := asked.Add(time.Second)
	s.NoteQuota("a", windows(asked, 10, time.Hour, 5, day), asked.Add(-time.Minute), asked.Add(-time.Minute))
	s.NoteReplyQuota("a", &protocol.Quota{Limits: windows(asked, 90, time.Hour, 5, day).Limits[:1]}, reply, reply)
	s.NoteQuota("a", windows(asked, 20, time.Hour, 60, day), asked, reply.Add(time.Second))
	last, _ := s.LastQuota("a")
	first, second := *last.Quota.Limits[0].UsedPercent, *last.Quota.Limits[1].UsedPercent
	if first != 90 || second != 60 {
		t.Errorf("used = %v and %v, want the reply's 90 and the check's newer 60", first, second)
	}
}

func TestChangingProviderDropsQuotaEvenIfACheckFinishesLate(t *testing.T) {
	s := NewState()
	router := func(provider string) *Router {
		r, err := New(Config{}, []Account{{ID: "one", Extension: provider}}, nil, s)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	prev, next := router("test/previous"), router("test/next")
	now := time.Now()
	s.NoteQuota("one", &protocol.Quota{Plan: "previous"}, now.Add(-time.Hour), now.Add(-time.Hour))
	s.NoteNoQuota("one", llm.Error{Code: llm.CodeUnsupported}, now.Add(time.Hour))
	prev.UseReadings(slowReading{quota: &protocol.Quota{Plan: "late"}, during: func() {
		s.Retain(prev, next, func(a, b *Account) bool { return a.Extension == b.Extension })
		if _, ok := s.LastQuota("one"); ok {
			t.Error("kept the previous provider's reading")
		}
		if _, ok := s.NoQuota("one", now); ok {
			t.Error("kept the previous provider's unsupported result")
		}
		s.NoteQuota("one", &protocol.Quota{Plan: "next"}, now, now)
	}})
	prev.Refresh(t.Context())
	if got, ok := s.FreshQuota("one", time.Now(), 2*time.Minute); !ok || got.Quota.Plan != "next" {
		t.Errorf("after a late check, quota = %v, want the new provider's", got.Quota)
	}
}
