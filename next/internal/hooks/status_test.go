package hooks

import (
	"context"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/internal/breaker"
	"github.com/stdotwork/pluxy/next/protocol"
)

func TestStatusCountsEachOutcomeOfAGate(t *testing.T) {
	fc := &fakeCaller{}
	p, _ := newPackage(t, fc, requestGate(OnErrorPass))
	steps := []func(){
		func() { fc.answer(protocol.HookResult{Action: protocol.HookContinue}, nil) },
		func() { fc.answer(refusal(403, "c", "no"), nil) },
		func() { fc.fail(TimedOut) },
		func() { fc.fail(Overloaded) },
		func() { fc.fail(Failed) },
		func() { fc.answer(protocol.HookResult{Action: "nonsense"}, nil) },
	}
	for _, set := range steps {
		set()
		runRequest(t, context.Background(), p, simpleRequest())
	}
	st := statusOf(p, "check")
	if st.Calls != 6 || st.Passed != 1 || st.Refused != 1 || st.Timeouts != 1 || st.Overloads != 1 || st.Errors != 2 || st.Replaced != 0 || st.Skipped != 0 || st.Dropped != 0 {
		t.Errorf("status %+v", st)
	}
	if st.Hook != "check" || st.Phase != protocol.HookPhaseRequest || st.Mode != protocol.HookGate || st.OnError != OnErrorPass || st.BudgetMS != DefaultBudgetMS {
		t.Errorf("status %+v", st)
	}
}

func TestStatusListsEveryHookInDeclarationOrder(t *testing.T) {
	d := requestGate(OnErrorRefuse)
	d.BudgetMS = ptr(40)
	p, _ := newPackage(t, &fakeCaller{}, requestObserve(), d, attemptTransform(), replyTap())
	p.Pool = func() (int, int, int) { return 7, 3, 2 }
	st := p.Status()
	if st.Package != "acme/guard" || st.Connections != 7 || st.Idle != 3 || st.Waiting != 2 || len(st.Hooks) != 4 {
		t.Fatalf("status %+v", st)
	}
	want := []HookStatus{
		{Hook: "watch", Phase: "request", Mode: "observe", BudgetMS: 200},
		{Hook: "check", Phase: "request", Mode: "gate", OnError: "refuse", BudgetMS: 40},
		{Hook: "head", Phase: "attempt", Mode: "transform", OnError: "pass", BudgetMS: 200},
		{Hook: "tap", Phase: "reply", Mode: "observe", BudgetMS: 200},
	}
	for i, h := range st.Hooks {
		w := want[i]
		if h.Hook != w.Hook || h.Phase != w.Phase || h.Mode != w.Mode || h.OnError != w.OnError || h.BudgetMS != w.BudgetMS || h.Breaker != BreakerClosed {
			t.Errorf("hook %d: %+v, want %+v", i, h, w)
		}
	}
}

func TestStatusWithoutAPoolReportsNoConnections(t *testing.T) {
	p, _ := newPackage(t, &fakeCaller{}, replyTap())
	if st := p.Status(); st.Connections != 0 || st.Idle != 0 || st.Waiting != 0 || st.Hooks == nil {
		t.Errorf("status %+v", st)
	}
}

func TestStatusPercentilesComeFromTheLatencyRing(t *testing.T) {
	p, _ := newPackage(t, &fakeCaller{}, requestGate(OnErrorPass))
	h := p.hooks[0]
	if st := statusOf(p, "check"); st.P50MS != 0 || st.P99MS != 0 {
		t.Fatalf("with no calls: %+v", st)
	}
	for i := 1; i <= 100; i++ {
		h.lat.add(time.Duration(i) * time.Millisecond)
	}
	st := statusOf(p, "check")
	if st.P50MS < 50 || st.P50MS > 51 || st.P99MS < 99 || st.P99MS > 100 {
		t.Errorf("for 1 to 100 ms: p50 %v p99 %v, want about 50 and 99", st.P50MS, st.P99MS)
	}

	for range 5 {
		h.lat.add(10 * time.Second)
	}
	for range 5000 {
		h.lat.add(time.Millisecond)
	}
	st = statusOf(p, "check")
	if st.P50MS != 1 || st.P99MS != 1 {
		t.Errorf("after 5000 newer 1 ms calls: p50 %v p99 %v, want the old slow ones forgotten", st.P50MS, st.P99MS)
	}
}

func TestStatusLatencyIsMeasuredOnTheCall(t *testing.T) {
	fc := &fakeCaller{}
	fc.reply = func(context.Context, seen) (protocol.HookResult, []byte, *Error) {
		time.Sleep(25 * time.Millisecond)
		return protocol.HookResult{Action: protocol.HookContinue}, nil, nil
	}
	p, _ := newPackage(t, fc, requestGate(OnErrorPass))
	for range 5 {
		runRequest(t, context.Background(), p, simpleRequest())
	}
	if st := statusOf(p, "check"); st.P50MS < 25 || st.P50MS > 2000 || st.P99MS < st.P50MS {
		t.Errorf("status %+v, want p50 of at least 25 ms", st)
	}
}

func TestStatusReportsTheBreakerAndHowOftenItOpened(t *testing.T) {
	fc := &fakeCaller{}
	p, clk := openBreaker(t, fc, OnErrorPass)
	if st := statusOf(p, "check"); st.Breaker != BreakerOpen || st.BreakerOpened != 1 {
		t.Fatalf("%+v", st)
	}
	clk.advance(breaker.OpenFor + time.Second)
	if st := statusOf(p, "check"); st.Breaker != BreakerClosed || st.BreakerOpened != 1 {
		t.Errorf("after the open time: %+v", st)
	}
	runRequest(t, context.Background(), p, simpleRequest())
	if st := statusOf(p, "check"); st.Breaker != BreakerOpen || st.BreakerOpened != 2 {
		t.Errorf("after a failed trial: %+v", st)
	}
}

func TestStatusCountsReplacementsOfBodiesAndHeaders(t *testing.T) {
	fc := &fakeCaller{}
	r, b := replace("new")
	fc.answer(r, b)
	p, _ := newPackage(t, fc, requestTransform("openai.chat"))
	runBody(t, context.Background(), p, "openai.chat", []byte("old"))
	if st := statusOf(p, "edit"); st.Replaced != 1 || st.Calls != 1 {
		t.Errorf("transform: %+v", st)
	}
	fc = &fakeCaller{}
	fc.answer(protocol.HookResult{Action: protocol.HookContinue, Headers: map[string]string{"X-A": "b"}}, nil)
	p, _ = newPackage(t, fc, attemptTransform())
	runAttempt(t, context.Background(), p, attemptOn("acc_0000000a"))
	if st := statusOf(p, "head"); st.Replaced != 1 || st.Calls != 1 {
		t.Errorf("headers: %+v", st)
	}
}
