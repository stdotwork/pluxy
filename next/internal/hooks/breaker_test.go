package hooks

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/internal/breaker"
	"github.com/stdotwork/pluxy/next/protocol"
)

func failN(t *testing.T, p *Package, clk *clock, n int, gap time.Duration) {
	t.Helper()
	for range n {
		runRequest(t, context.Background(), p, simpleRequest())
		clk.advance(gap)
	}
}

func openBreaker(t *testing.T, fc *fakeCaller, onError string) (*Package, *clock) {
	t.Helper()
	fc.fail(TimedOut)
	p, clk := newPackage(t, fc, requestGate(onError))
	failN(t, p, clk, 5, time.Second)
	if st := statusOf(p, "check"); st.Breaker != BreakerOpen || st.BreakerOpened != 1 {
		t.Fatalf("after 5 timeouts the status is %+v, want the breaker open once", st)
	}
	return p, clk
}

func TestFiveFailuresWithinAMinuteOpenTheBreaker(t *testing.T) {
	for _, onError := range []string{OnErrorPass, OnErrorRefuse} {
		t.Run(onError, func(t *testing.T) {
			fc := &fakeCaller{}
			fc.fail(TimedOut)
			p, clk := newPackage(t, fc, requestGate(onError))
			failN(t, p, clk, 4, 5*time.Second)
			if st := statusOf(p, "check"); st.Breaker != BreakerClosed || st.BreakerOpened != 0 {
				t.Fatalf("after 4 timeouts: %+v", st)
			}
			if fc.count() != 4 {
				t.Fatalf("%d calls after 4 requests", fc.count())
			}
			failN(t, p, clk, 1, time.Second)
			st := statusOf(p, "check")
			if st.Breaker != BreakerOpen || st.BreakerOpened != 1 || st.Timeouts != 5 || st.Skipped != 0 {
				t.Fatalf("after 5 timeouts: %+v", st)
			}

			before := fc.count()
			e := runRequest(t, context.Background(), p, simpleRequest())
			if fc.count() != before {
				t.Fatalf("the open breaker still called the program")
			}
			st = statusOf(p, "check")
			if st.Skipped != 1 || st.Calls != 5 || st.Timeouts != 5 {
				t.Errorf("status %+v, want one skip and no new call", st)
			}
			switch onError {
			case OnErrorPass:
				if e != nil {
					t.Errorf("on_error pass refused while the breaker was open: %+v", e)
				}
			case OnErrorRefuse:
				if e == nil || e.Status != http.StatusServiceUnavailable || e.RefusedBy != "acme/guard" || !strings.Contains(e.Message, "Acme guard") || !strings.Contains(e.Message, "hook check") {
					t.Errorf("on_error refuse while the breaker was open: %+v", e)
				}
			}
			clk.advance(breaker.OpenFor / 2)
			runRequest(t, context.Background(), p, simpleRequest())
			if fc.count() != before || statusOf(p, "check").Skipped != 2 {
				t.Errorf("halfway through the open time the program was called: %d calls, status %+v", fc.count(), statusOf(p, "check"))
			}
		})
	}
}

func TestFailuresSpreadOverMoreThanAMinuteDoNotOpenTheBreaker(t *testing.T) {
	fc := &fakeCaller{}
	fc.fail(TimedOut)
	p, clk := newPackage(t, fc, requestGate(OnErrorRefuse))
	failN(t, p, clk, 4, time.Second)
	clk.advance(time.Minute + time.Second)
	failN(t, p, clk, 4, time.Second)
	if st := statusOf(p, "check"); st.Breaker != BreakerClosed || st.BreakerOpened != 0 || st.Timeouts != 8 {
		t.Fatalf("8 timeouts, 4 in each of two minutes: %+v", st)
	}
	failN(t, p, clk, 1, time.Second)
	if st := statusOf(p, "check"); st.Breaker != BreakerOpen || st.BreakerOpened != 1 {
		t.Fatalf("the 5th timeout inside one minute: %+v", st)
	}
}

func TestFailuresOfEveryKindButOverloadOpenTheBreaker(t *testing.T) {
	for name, kind := range map[string]Failure{"errors": Failed, "timeouts": TimedOut} {
		fc := &fakeCaller{}
		fc.fail(kind)
		p, clk := newPackage(t, fc, requestGate(OnErrorPass))
		failN(t, p, clk, 5, time.Second)
		if st := statusOf(p, "check"); st.Breaker != BreakerOpen {
			t.Errorf("5 %s: %+v", name, st)
		}
	}
	fc := &fakeCaller{}
	fc.answer(refusal(200, "c", "m"), nil)
	p, clk := newPackage(t, fc, requestGate(OnErrorPass))
	failN(t, p, clk, 5, time.Second)
	if st := statusOf(p, "check"); st.Breaker != BreakerOpen || st.Errors != 5 {
		t.Errorf("5 invalid answers: %+v", st)
	}
}

func TestTrialCallAfterTheOpenTimeClosesTheBreakerOnSuccess(t *testing.T) {
	fc := &fakeCaller{}
	p, clk := openBreaker(t, fc, OnErrorRefuse)
	clk.advance(breaker.OpenFor + time.Second)
	fc.answer(protocol.HookResult{Action: protocol.HookContinue}, nil)
	before := fc.count()
	if e := runRequest(t, context.Background(), p, simpleRequest()); e != nil {
		t.Fatalf("the trial call was refused: %+v", e)
	}
	if fc.count() != before+1 {
		t.Fatalf("the trial call did not reach the program")
	}
	if st := statusOf(p, "check"); st.Breaker != BreakerClosed || st.BreakerOpened != 1 {
		t.Errorf("after the trial: %+v", st)
	}
	for range 3 {
		runRequest(t, context.Background(), p, simpleRequest())
	}
	if fc.count() != before+4 {
		t.Errorf("after the breaker closed %d calls reached the program, want 4", fc.count()-before)
	}
}

func TestFailedTrialCallOpensTheBreakerAgain(t *testing.T) {
	fc := &fakeCaller{}
	p, clk := openBreaker(t, fc, OnErrorPass)
	clk.advance(breaker.OpenFor + time.Second)
	before := fc.count()
	runRequest(t, context.Background(), p, simpleRequest())
	if fc.count() != before+1 {
		t.Fatal("no trial call")
	}
	if st := statusOf(p, "check"); st.Breaker != BreakerOpen || st.BreakerOpened != 2 {
		t.Fatalf("after the failed trial: %+v", st)
	}
	runRequest(t, context.Background(), p, simpleRequest())
	if fc.count() != before+1 {
		t.Errorf("the breaker called the program again right after a failed trial")
	}
}

func TestOnlyOneTrialCallRunsAtATime(t *testing.T) {
	fc := &fakeCaller{}
	p, clk := openBreaker(t, fc, OnErrorPass)
	clk.advance(breaker.OpenFor + time.Second)
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	fc.reply = func(context.Context, seen) (protocol.HookResult, []byte, *Error) {
		entered <- struct{}{}
		<-release
		return protocol.HookResult{Action: protocol.HookContinue}, nil, nil
	}
	before := fc.count()
	done := make(chan struct{})
	go func() {
		runRequest(t, context.Background(), p, simpleRequest())
		close(done)
	}()
	<-entered
	runRequest(t, context.Background(), p, simpleRequest())
	if fc.count() != before+1 {
		t.Errorf("a second call reached the program during the trial: %d calls", fc.count()-before)
	}
	close(release)
	<-done
	if st := statusOf(p, "check"); st.Breaker != BreakerClosed {
		t.Errorf("after the trial: %+v", st)
	}
}

func TestOverloadsNeverCountTowardTheBreaker(t *testing.T) {
	fc := &fakeCaller{}
	fc.fail(Overloaded)
	p, clk := newPackage(t, fc, requestGate(OnErrorRefuse))
	failN(t, p, clk, 40, 100*time.Millisecond)
	st := statusOf(p, "check")
	if st.Breaker != BreakerClosed || st.BreakerOpened != 0 || st.Overloads != 40 || st.Skipped != 0 || fc.count() != 40 {
		t.Fatalf("after 40 overloads: %+v, %d calls", st, fc.count())
	}
}

func TestOverloadsDoNotAddToTheFailuresBeforeThem(t *testing.T) {
	fc := &fakeCaller{}
	fc.fail(TimedOut)
	p, clk := newPackage(t, fc, requestGate(OnErrorRefuse))
	failN(t, p, clk, 4, time.Second)
	fc.fail(Overloaded)
	failN(t, p, clk, 20, time.Second)
	if st := statusOf(p, "check"); st.Breaker != BreakerClosed || st.BreakerOpened != 0 {
		t.Fatalf("4 timeouts and 20 overloads: %+v", st)
	}
	fc.fail(TimedOut)
	failN(t, p, clk, 1, time.Second)
	if st := statusOf(p, "check"); st.Breaker != BreakerOpen || st.BreakerOpened != 1 {
		t.Fatalf("the 5th timeout after the overloads: %+v", st)
	}
}

func TestOverloadedTrialCallNeitherClosesNorReopensTheBreaker(t *testing.T) {
	fc := &fakeCaller{}
	p, clk := openBreaker(t, fc, OnErrorPass)
	clk.advance(breaker.OpenFor + time.Second)
	fc.fail(Overloaded)
	before := fc.count()
	runRequest(t, context.Background(), p, simpleRequest())
	if st := statusOf(p, "check"); st.BreakerOpened != 1 || st.Overloads != 1 {
		t.Fatalf("after an overloaded trial: %+v", st)
	}
	fc.answer(protocol.HookResult{Action: protocol.HookContinue}, nil)
	runRequest(t, context.Background(), p, simpleRequest())
	if fc.count() != before+2 {
		t.Fatalf("the next call was not a trial call: %d calls", fc.count()-before)
	}
	runRequest(t, context.Background(), p, simpleRequest())
	if fc.count() != before+3 || statusOf(p, "check").Breaker != BreakerClosed {
		t.Errorf("after the successful trial: %d calls, status %+v", fc.count()-before, statusOf(p, "check"))
	}
}

func TestCallsEndedByTheRequestsCancelNeverCountTowardTheBreaker(t *testing.T) {
	fc := &fakeCaller{}
	fc.fail(Failed)
	p, clk := newPackage(t, fc, requestGate(OnErrorPass))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for range 20 {
		runRequest(t, ctx, p, simpleRequest())
		clk.advance(time.Second)
	}
	if st := statusOf(p, "check"); st.Breaker != BreakerClosed || st.BreakerOpened != 0 {
		t.Fatalf("after 20 failures of cancelled requests: %+v", st)
	}
}

func TestEachHookHasItsOwnBreaker(t *testing.T) {
	fc := &fakeCaller{}
	fc.reply = func(_ context.Context, s seen) (protocol.HookResult, []byte, *Error) {
		if s.call.Hook == "flaky" {
			return protocol.HookResult{}, nil, Errorf(TimedOut, "slow")
		}
		return protocol.HookResult{Action: protocol.HookContinue}, nil, nil
	}
	flaky, steady := requestGate(OnErrorPass), requestGate(OnErrorPass)
	flaky.ID, steady.ID = "flaky", "steady"
	p, clk := newPackage(t, fc, flaky, steady)
	failN(t, p, clk, 5, time.Second)
	if a, b := statusOf(p, "flaky"), statusOf(p, "steady"); a.Breaker != BreakerOpen || b.Breaker != BreakerClosed || b.Calls != 5 || b.Skipped != 0 {
		t.Errorf("flaky %+v, steady %+v", a, b)
	}
	runRequest(t, context.Background(), p, simpleRequest())
	if b := statusOf(p, "steady"); b.Calls != 6 {
		t.Errorf("steady %+v: the other hook's breaker stopped it", b)
	}
}

func TestAfterASuccessfulTrialCallsRunAtTheSameTimeAgain(t *testing.T) {
	fc := &fakeCaller{}
	p, clk := openBreaker(t, fc, OnErrorRefuse)
	clk.advance(breaker.OpenFor + time.Second)
	fc.answer(protocol.HookResult{Action: protocol.HookContinue}, nil)
	if e := runRequest(t, context.Background(), p, simpleRequest()); e != nil {
		t.Fatalf("the trial call was refused: %+v", e)
	}
	before := fc.count()
	entered := make(chan struct{}, 2)
	release := make(chan struct{})
	fc.reply = func(context.Context, seen) (protocol.HookResult, []byte, *Error) {
		entered <- struct{}{}
		<-release
		return protocol.HookResult{Action: protocol.HookContinue}, nil, nil
	}
	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			runRequest(t, context.Background(), p, simpleRequest())
		}()
	}
	for range 2 {
		select {
		case <-entered:
		case <-time.After(5 * time.Second):
			close(release)
			wg.Wait()
			t.Fatalf("only %d of 2 concurrent calls reached the program after the breaker closed", fc.count()-before)
		}
	}
	close(release)
	wg.Wait()
}
