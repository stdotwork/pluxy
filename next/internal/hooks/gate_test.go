package hooks

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/internal/contrib"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

func refusal(status int, code, message string) protocol.HookResult {
	return protocol.HookResult{Action: protocol.HookRefuse, Status: status, Code: code, Message: message}
}

func TestGateContinueLetsTheRequestOn(t *testing.T) {
	fc := &fakeCaller{}
	p, _ := newPackage(t, fc, requestGate(OnErrorRefuse))
	if e := runRequest(t, context.Background(), p, simpleRequest()); e != nil {
		t.Fatalf("a gate that answered continue refused: %+v", e)
	}
	calls := fc.calls()
	if len(calls) != 1 {
		t.Fatalf("%d calls, want 1", len(calls))
	}
	c := calls[0]
	if c.call.Hook != "check" || c.call.Phase != protocol.HookPhaseRequest || c.call.Mode != protocol.HookGate || c.budget != DefaultBudgetMS*time.Millisecond || c.body != nil {
		t.Errorf("the call was %+v, budget %v, body %q", c.call, c.budget, c.body)
	}
	if st := statusOf(p, "check"); st.Calls != 1 || st.Passed != 1 || st.Refused != 0 || st.Errors != 0 || st.Timeouts != 0 || st.Breaker != BreakerClosed {
		t.Errorf("status %+v", st)
	}
}

func TestGateUsesItsDeclaredBudget(t *testing.T) {
	fc := &fakeCaller{}
	d := requestGate(OnErrorPass)
	d.BudgetMS = ptr(75)
	p, _ := newPackage(t, fc, d)
	runRequest(t, context.Background(), p, simpleRequest())
	if c := fc.calls(); len(c) != 1 || c[0].budget != 75*time.Millisecond || c[0].call.BudgetMS != 0 {
		t.Errorf("calls %+v, want one with the 75ms budget", c)
	}
	if st := statusOf(p, "check"); st.BudgetMS != 75 {
		t.Errorf("status budget %d, want 75", st.BudgetMS)
	}
}

func TestGateRefusalCarriesTheHooksStatusCodeAndMessage(t *testing.T) {
	cases := []struct {
		status int
		code   string
	}{
		{400, llm.CodeInvalidRequest},
		{401, llm.CodeAuth},
		{403, llm.CodePermission},
		{404, llm.CodeNotFound},
		{422, llm.CodeInvalidRequest},
		{429, llm.CodeRateLimit},
		{451, llm.CodeInvalidRequest},
		{500, llm.CodeUnavailable},
		{503, llm.CodeUnavailable},
		{599, llm.CodeUnavailable},
	}
	for _, onError := range []string{OnErrorPass, OnErrorRefuse} {
		for _, c := range cases {
			fc := &fakeCaller{}
			fc.answer(refusal(c.status, "no_keys", "keys are not allowed here"), nil)
			p, _ := newPackage(t, fc, requestGate(onError))
			e := runRequest(t, context.Background(), p, simpleRequest())
			if e == nil {
				t.Fatalf("on_error %s, status %d: the request went on", onError, c.status)
			}
			if e.Status != c.status || e.Code != c.code || e.ProviderCode != "no_keys" || e.RefusedBy != "acme/guard" {
				t.Errorf("on_error %s, status %d: refusal %+v", onError, c.status, e)
			}
			if !strings.Contains(e.Message, "keys are not allowed here") || !strings.Contains(e.Message, "Acme guard") {
				t.Errorf("on_error %s, status %d: message %q lacks the hook's message or the package", onError, c.status, e.Message)
			}
			st := statusOf(p, "check")
			if st.Refused != 1 || st.Errors != 0 || st.Passed != 0 || st.Breaker != BreakerClosed {
				t.Errorf("on_error %s, status %d: status %+v", onError, c.status, st)
			}
		}
	}
}

func TestGateRefusalAtTheLimitsOfWhatIsValid(t *testing.T) {
	long := strings.Repeat("é", 1000)
	for _, r := range []protocol.HookResult{refusal(400, "", "x"), refusal(599, "", long)} {
		fc := &fakeCaller{}
		fc.answer(r, nil)
		p, _ := newPackage(t, fc, requestGate(OnErrorRefuse))
		e := runRequest(t, context.Background(), p, simpleRequest())
		if e == nil || e.Status != r.Status || !strings.Contains(e.Message, r.Message) || e.RefusedBy != "acme/guard" {
			t.Errorf("refusal %d with %d characters: %+v", r.Status, len([]rune(r.Message)), e)
		}
		if st := statusOf(p, "check"); st.Refused != 1 || st.Errors != 0 {
			t.Errorf("status %+v", st)
		}
	}
}

func TestGateInvalidAnswerCountsAsAnError(t *testing.T) {
	cases := []struct {
		name string
		res  protocol.HookResult
		body []byte
	}{
		{"an action it does not know", protocol.HookResult{Action: "maybe"}, nil},
		{"no action", protocol.HookResult{}, nil},
		{"refusal with status 0", refusal(0, "c", "m"), nil},
		{"refusal with status 200", refusal(200, "c", "m"), nil},
		{"refusal with status 399", refusal(399, "c", "m"), nil},
		{"refusal with status 600", refusal(600, "c", "m"), nil},
		{"refusal without a message", refusal(403, "c", ""), nil},
		{"refusal with a message of 1001 characters", refusal(403, "c", strings.Repeat("é", 1001)), nil},
		{"refusal with a message that is not UTF-8", refusal(403, "c", "bad \xff\xfe bytes"), nil},
		{"continue with a body", protocol.HookResult{Action: protocol.HookContinue}, []byte("x")},
		{"continue with headers", protocol.HookResult{Action: protocol.HookContinue, Headers: map[string]string{"X-A": "b"}}, nil},
		{"replace from a gate", protocol.HookResult{Action: protocol.HookReplace}, []byte("x")},
		{"refuse with a body", refusal(403, "c", "m"), []byte("x")},
		{"refuse with headers", protocol.HookResult{Action: protocol.HookRefuse, Status: 403, Message: "m", Headers: map[string]string{"X-A": "b"}}, nil},
	}
	for _, c := range cases {
		t.Run(c.name+"/pass", func(t *testing.T) {
			fc := &fakeCaller{}
			fc.answer(c.res, c.body)
			p, _ := newPackage(t, fc, requestGate(OnErrorPass))
			if e := runRequest(t, context.Background(), p, simpleRequest()); e != nil {
				t.Errorf("on_error pass refused the request: %+v", e)
			}
			if st := statusOf(p, "check"); st.Errors != 1 || st.Refused != 0 || st.Passed != 0 || st.Calls != 1 {
				t.Errorf("status %+v, want one error", st)
			}
		})
		t.Run(c.name+"/refuse", func(t *testing.T) {
			fc := &fakeCaller{}
			fc.answer(c.res, c.body)
			p, _ := newPackage(t, fc, requestGate(OnErrorRefuse))
			e := runRequest(t, context.Background(), p, simpleRequest())
			if e == nil || e.Status != http.StatusServiceUnavailable || e.Code != llm.CodeUnavailable || e.RefusedBy != "acme/guard" {
				t.Fatalf("on_error refuse: %+v", e)
			}
			if st := statusOf(p, "check"); st.Errors != 1 || st.Refused != 0 || st.Passed != 0 {
				t.Errorf("status %+v, want one error", st)
			}
		})
	}
}

func TestGateFailureFollowsOnError(t *testing.T) {
	kinds := []struct {
		name string
		kind Failure
	}{
		{"an error", Failed},
		{"a timeout", TimedOut},
		{"an overload", Overloaded},
	}
	for _, k := range kinds {
		t.Run(k.name+"/pass", func(t *testing.T) {
			fc := &fakeCaller{}
			fc.fail(k.kind)
			p, _ := newPackage(t, fc, requestGate(OnErrorPass))
			if e := runRequest(t, context.Background(), p, simpleRequest()); e != nil {
				t.Fatalf("on_error pass refused the request: %+v", e)
			}
			checkFailureCounted(t, statusOf(p, "check"), k.kind)
		})
		t.Run(k.name+"/refuse", func(t *testing.T) {
			fc := &fakeCaller{}
			fc.fail(k.kind)
			p, _ := newPackage(t, fc, requestGate(OnErrorRefuse))
			e := runRequest(t, context.Background(), p, simpleRequest())
			if e == nil {
				t.Fatal("on_error refuse let the request on")
			}
			if e.Status != http.StatusServiceUnavailable || e.Code != llm.CodeUnavailable || e.RefusedBy != "acme/guard" {
				t.Errorf("refusal %+v", e)
			}
			if !strings.Contains(e.Message, "Acme guard") || !strings.Contains(e.Message, "hook check") {
				t.Errorf("message %q does not name the package and the hook", e.Message)
			}
			checkFailureCounted(t, statusOf(p, "check"), k.kind)
		})
	}
}

func checkFailureCounted(t *testing.T, st HookStatus, kind Failure) {
	t.Helper()
	want := HookStatus{Calls: 1}
	switch kind {
	case TimedOut:
		want.Timeouts = 1
	case Overloaded:
		want.Overloads = 1
	default:
		want.Errors = 1
	}
	if st.Calls != want.Calls || st.Timeouts != want.Timeouts || st.Overloads != want.Overloads || st.Errors != want.Errors || st.Passed != 0 || st.Refused != 0 {
		t.Errorf("status %+v, want calls %d timeouts %d overloads %d errors %d", st, want.Calls, want.Timeouts, want.Overloads, want.Errors)
	}
}

func TestRefusalNamesThePackageByIDWhenItHasNoTitle(t *testing.T) {
	fc := &fakeCaller{}
	fc.fail(Failed)
	p, err := New("acme/untitled", "", []Decl{requestGate(OnErrorRefuse)}, fc)
	if err != nil {
		t.Fatal(err)
	}
	e := runRequest(t, context.Background(), p, simpleRequest())
	if e == nil || !strings.Contains(e.Message, "acme/untitled") || e.RefusedBy != "acme/untitled" {
		t.Fatalf("refusal %+v", e)
	}
}

func TestGateGetsTheRequestsInfoWithoutItsCredentials(t *testing.T) {
	fc := &fakeCaller{}
	p, _ := newPackage(t, fc, requestGate(OnErrorPass))
	h := http.Header{}
	h.Set("User-Agent", "claude-cli/9")
	h.Set("Authorization", "Bearer client-secret")
	h.Set("X-Api-Key", "client-secret")
	h.Set("Cookie", "session=client-secret")
	h.Set("X-Trace", "abc")
	h.Add("Accept", "text/event-stream")
	h.Add("Accept", "application/json")
	ctx := contrib.WithInfo(context.Background(), &contrib.Info{ID: "req-7", Entry: contrib.EntryGenerate, Format: llm.FormatAnthropicMessages, Model: "claude-x", Stream: true, Size: 321, Header: h})
	runRequest(t, ctx, p, simpleRequest())
	calls := fc.calls()
	if len(calls) != 1 {
		t.Fatalf("%d calls", len(calls))
	}
	r := calls[0].call.Request
	if r.ID != "req-7" || r.Entry != "generate" || r.Format != llm.FormatAnthropicMessages || r.Model != "claude-x" || !r.Stream || r.Size != 321 || r.Client != "claude-cli/9" {
		t.Errorf("request info %+v", r)
	}
	if r.Headers["x-trace"] != "abc" || r.Headers["accept"] != "text/event-stream, application/json" || r.Headers["user-agent"] != "claude-cli/9" {
		t.Errorf("headers %v", r.Headers)
	}
	for name, v := range r.Headers {
		if strings.Contains(v, "client-secret") || name == "authorization" || name == "x-api-key" || name == "cookie" {
			t.Errorf("the call carries the client's credential in header %s: %q", name, v)
		}
	}
}

func TestGatesRunInOrderAndTheFirstRefusalEndsIt(t *testing.T) {
	fc := &fakeCaller{}
	fc.reply = func(_ context.Context, s seen) (protocol.HookResult, []byte, *Error) {
		if s.call.Hook == "first" {
			return refusal(403, "stop", "first says no"), nil, nil
		}
		return protocol.HookResult{Action: protocol.HookContinue}, nil, nil
	}
	first, second := requestGate(OnErrorPass), requestGate(OnErrorPass)
	first.ID, second.ID = "first", "second"
	p, _ := newPackage(t, fc, first, second)
	e := runRequest(t, context.Background(), p, simpleRequest())
	if e == nil || !strings.Contains(e.Message, "first says no") {
		t.Fatalf("refusal %+v", e)
	}
	if calls := fc.calls(); len(calls) != 1 || calls[0].call.Hook != "first" {
		t.Errorf("calls %+v, want only the first gate", calls)
	}

	fc.answer(protocol.HookResult{Action: protocol.HookContinue}, nil)
	if e := runRequest(t, context.Background(), p, simpleRequest()); e != nil {
		t.Fatalf("both gates continue: %+v", e)
	}
	calls := fc.calls()
	if len(calls) != 3 || calls[1].call.Hook != "first" || calls[2].call.Hook != "second" {
		t.Errorf("calls %+v, want first then second", calls)
	}
}

func blockingCaller() (*fakeCaller, chan struct{}, func()) {
	fc := &fakeCaller{}
	release := make(chan struct{})
	var once sync.Once
	fc.reply = func(ctx context.Context, _ seen) (protocol.HookResult, []byte, *Error) {
		<-release
		if ctx.Err() != nil {
			return protocol.HookResult{}, nil, Errorf(Failed, "the call's context ended")
		}
		return protocol.HookResult{Action: protocol.HookContinue}, nil, nil
	}
	return fc, release, func() { once.Do(func() { close(release) }) }
}

func TestObserveHookNeverHoldsTheRequest(t *testing.T) {
	fc, _, release := blockingCaller()
	defer release()
	p, _ := newPackage(t, fc, requestObserve("messages.last"))
	done := make(chan *llm.Error)
	go func() { done <- runRequest(t, context.Background(), p, simpleRequest()) }()
	select {
	case e := <-done:
		if e != nil {
			t.Fatalf("an observe hook refused the request: %+v", e)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the request waited for an observe hook")
	}
	eventually(t, "the observe call to start", func() bool { return fc.count() == 1 })
	c := fc.calls()[0]
	if c.call.Hook != "watch" || c.call.Mode != protocol.HookObserve || c.body != nil || len(c.call.Fields) != 1 {
		t.Errorf("call %+v", c)
	}
	if st := statusOf(p, "watch"); st.Passed != 0 || st.Calls != 1 {
		t.Errorf("while the call runs: %+v", st)
	}
	release()
	eventually(t, "the observe call to end", func() bool { return statusOf(p, "watch").Passed == 1 })
}

func TestObserveHookFailureNeverRefusesTheRequest(t *testing.T) {
	for _, kind := range []Failure{Failed, TimedOut, Overloaded} {
		fc := &fakeCaller{}
		fc.fail(kind)
		p, _ := newPackage(t, fc, requestObserve())
		if e := runRequest(t, context.Background(), p, simpleRequest()); e != nil {
			t.Fatalf("kind %d: %+v", kind, e)
		}
		eventually(t, "the failed call to be counted", func() bool {
			st := statusOf(p, "watch")
			return st.Timeouts+st.Overloads+st.Errors == 1
		})
		if st := statusOf(p, "watch"); st.OnError != "" || st.Refused != 0 {
			t.Errorf("status %+v", st)
		}
	}
}

func TestObserveCallsRunUnderASemaphoreAndTheRestAreDropped(t *testing.T) {
	fc, _, release := blockingCaller()
	defer release()
	p, _ := newPackage(t, fc, requestObserve())
	extra := 10
	for range AsyncQueue + extra {
		if e := runRequest(t, context.Background(), p, simpleRequest()); e != nil {
			t.Fatalf("an observe hook refused: %+v", e)
		}
	}
	eventually(t, "the semaphore to fill", func() bool { return fc.count() == AsyncQueue })
	st := statusOf(p, "watch")
	if st.Dropped != int64(extra) || st.Calls != AsyncQueue {
		t.Fatalf("status %+v, want %d calls and %d dropped", st, AsyncQueue, extra)
	}
	if len(p.async) != AsyncQueue {
		t.Errorf("%d calls hold the semaphore, want %d", len(p.async), AsyncQueue)
	}
	release()
	eventually(t, "the calls to end", func() bool { return statusOf(p, "watch").Passed == AsyncQueue && len(p.async) == 0 })
	runRequest(t, context.Background(), p, simpleRequest())
	eventually(t, "a call after the semaphore freed", func() bool { return fc.count() == AsyncQueue+1 })
	if st := statusOf(p, "watch"); st.Dropped != int64(extra) {
		t.Errorf("dropped %d after the semaphore freed, want it unchanged at %d", st.Dropped, extra)
	}
}

func TestObserveCallOutlivesTheRequestThatStartedIt(t *testing.T) {
	fc, _, release := blockingCaller()
	defer release()
	p, _ := newPackage(t, fc, requestObserve())
	ctx, cancel := context.WithCancel(context.Background())
	runRequest(t, ctx, p, simpleRequest())
	eventually(t, "the call to start", func() bool { return fc.count() == 1 })
	cancel()
	release()
	eventually(t, "the call to end", func() bool { return statusOf(p, "watch").Passed == 1 })
	if st := statusOf(p, "watch"); st.Errors != 0 {
		t.Errorf("status %+v: the call saw the request's cancel", st)
	}
}

func TestObserveHookAnswersThatAreNotContinueCountAsErrorsAndOpenTheBreaker(t *testing.T) {
	fc := &fakeCaller{}
	fc.answer(refusal(403, "c", "m"), nil)
	p, _ := newPackage(t, fc, requestObserve())
	for range 5 {
		if e := runRequest(t, context.Background(), p, simpleRequest()); e != nil {
			t.Fatalf("an observe hook refused the request: %+v", e)
		}
	}
	eventually(t, "five invalid answers to be counted", func() bool { return statusOf(p, "watch").Errors == 5 })
	if st := statusOf(p, "watch"); st.Passed != 0 || st.Breaker != BreakerOpen {
		t.Errorf("status %+v, want 5 errors, no passes and the breaker open", st)
	}
}
