package sdk

import (
	"context"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

func quotaRun(t *testing.T, handler func(context.Context, Call, *Stream) error) []llm.Event {
	t.Helper()
	socket, stdin, _ := startServe(t, Extension{ID: "test/sdk", Version: "0.0.0", Generate: handler})
	defer stdin.Close()
	conn := dial(t, socket)
	defer conn.Close()
	call := protocol.Call{Type: protocol.TypeCall, ID: "c-1", Op: protocol.OpGenerate, Account: &protocol.Account{ID: "a"},
		Request: &llm.Request{Model: "m"}}
	if err := protocol.WriteFrame(conn, call); err != nil {
		t.Fatal(err)
	}
	var evs []llm.Event
	for {
		var r protocol.Reply
		if err := protocol.ReadFrame(conn, &r); err != nil {
			t.Fatalf("after %v: %v", evs, err)
		}
		evs = append(evs, r.Event)
		if r.Event.Terminal() {
			return evs
		}
	}
}

func shown(id string, used float64) *protocol.Quota {
	return &protocol.Quota{Limits: []protocol.QuotaLimit{{ID: id, UsedPercent: &used}}}
}

func limitsOf(q *protocol.Quota) map[string]float64 {
	out := map[string]float64{}
	if q != nil {
		for _, l := range q.Limits {
			out[l.ID] = *l.UsedPercent
		}
	}
	return out
}

func TestStreamQuotaRidesTheNextStartOrEnd(t *testing.T) {
	evs := quotaRun(t, func(_ context.Context, _ Call, out *Stream) error {
		out.Quota(shown("five_hour", 10))
		out.Quota(&protocol.Quota{Plan: "Pro", Limits: []protocol.QuotaLimit{{ID: "weekly", UsedPercent: new(float64)}}})
		out.Quota(shown("five_hour", 11))
		if err := out.Start(llm.ResponseInfo{ID: "r"}); err != nil {
			return err
		}
		item, err := out.StartItem(llm.ItemStart{Kind: llm.ItemMessage})
		if err != nil {
			return err
		}
		out.Quota(shown("code_review", 3))
		if err := out.Text(item, "hi"); err != nil {
			return err
		}
		if err := out.EndItem(item); err != nil {
			return err
		}
		return out.Finish(llm.Finish{Reason: llm.FinishStop}, nil)
	})
	start, finish := evs[0], evs[len(evs)-1]
	if got := limitsOf(start.AccountQuota); start.Type != llm.EventResponseStart || len(got) != 2 || got["five_hour"] != 11 || got["weekly"] != 0 ||
		start.AccountQuota.Plan != "Pro" {
		t.Fatalf("start's quota = %+v, want five_hour 11 and weekly 0 with the plan", start.AccountQuota)
	}
	for _, ev := range evs[1 : len(evs)-1] {
		if ev.AccountQuota != nil {
			t.Fatalf("%s carries quota %+v", ev.Type, ev.AccountQuota)
		}
	}
	if got := limitsOf(finish.AccountQuota); finish.Type != llm.EventFinish || len(got) != 1 || got["code_review"] != 3 {
		t.Fatalf("finish's quota = %+v, want only what came after the start", finish.AccountQuota)
	}
}

func TestStreamQuotaRidesTheErrorAHandlerReturns(t *testing.T) {
	evs := quotaRun(t, func(_ context.Context, _ Call, out *Stream) error {
		out.Quota(shown("five_hour", 100))
		return &llm.Error{Code: llm.CodeQuota, Message: "used up", Status: 429, Retryable: true}
	})
	if len(evs) != 1 || evs[0].Type != llm.EventError || limitsOf(evs[0].AccountQuota)["five_hour"] != 100 {
		t.Fatalf("events = %+v, want one error carrying five_hour at 100", evs)
	}
}

func TestStreamQuotaKeepsPlanFieldsALaterReportLeavesOut(t *testing.T) {
	evs := quotaRun(t, func(_ context.Context, _ Call, out *Stream) error {
		out.Quota(&protocol.Quota{Plan: "pro", PlanTier: "200", PlanEndsAt: 1_900_000_000})
		out.Quota(&protocol.Quota{Plan: "pro", Limits: []protocol.QuotaLimit{{ID: "five_hour", UsedPercent: new(float64)}}})
		return out.Start(llm.ResponseInfo{ID: "r"})
	})
	if q := evs[0].AccountQuota; q == nil || q.Plan != "pro" || q.PlanTier != "200" || q.PlanEndsAt != 1_900_000_000 {
		t.Fatalf("start's quota = %+v, want plan pro, tier 200 and the end kept", q)
	}
}

func TestStreamQuotaCarriesTheTimeOfItsFirstReport(t *testing.T) {
	first := make(chan [2]time.Time, 1)
	evs := quotaRun(t, func(_ context.Context, _ Call, out *Stream) error {
		before := time.Now()
		out.Quota(shown("five_hour", 10))
		first <- [2]time.Time{before, time.Now()}
		time.Sleep(50 * time.Millisecond)
		out.Quota(shown("weekly", 3))
		if err := out.Start(llm.ResponseInfo{ID: "r"}); err != nil {
			return err
		}
		out.Quota(shown("five_hour", 11))
		return out.Finish(llm.Finish{Reason: llm.FinishStop}, nil)
	})
	start, finish := evs[0], evs[len(evs)-1]
	times := <-first
	before, after := times[0], times[1]
	if at := start.AccountQuotaAt; at < before.UnixMilli() || at > after.UnixMilli() {
		t.Errorf("start's account_quota_at = %d, want the first report's time, %d to %d", at, before.UnixMilli(), after.UnixMilli())
	}
	if finish.AccountQuotaAt <= after.UnixMilli() {
		t.Errorf("finish's account_quota_at = %d, want the time of the report after the start, past %d", finish.AccountQuotaAt, after.UnixMilli())
	}
}
