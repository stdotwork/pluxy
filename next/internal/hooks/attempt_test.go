package hooks

import (
	"context"
	"maps"
	"net/http"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/contrib"
	"github.com/stdotwork/pluxy/next/internal/route"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

func attemptOn(public string) *contrib.Attempt {
	return &contrib.Attempt{Account: "internal-" + public, Public: public, Extension: "acme/provider", Model: "model-1", LLM: simpleRequest()}
}

func TestAttemptHookIsToldTheAccountWithoutItsInternalID(t *testing.T) {
	fc := &fakeCaller{}
	p, _ := newPackage(t, fc, attemptGate(OnErrorPass))
	if e := runAttempt(t, context.Background(), p, attemptOn("acc_0000000a")); e != nil {
		t.Fatalf("%+v", e)
	}
	c := fc.calls()
	if len(c) != 1 || c[0].call.Account == nil || *c[0].call.Account != (protocol.HookAccount{ID: "acc_0000000a", Provider: "acme/provider", Model: "model-1"}) {
		t.Fatalf("calls %+v", c)
	}
	if c[0].call.Phase != protocol.HookPhaseAttempt || c[0].call.Mode != protocol.HookGate || c[0].body != nil {
		t.Errorf("call %+v", c[0].call)
	}
}

func TestAttemptGateRefusalCarriesTheHooksStatusCodeAndMessage(t *testing.T) {
	fc := &fakeCaller{}
	fc.answer(refusal(429, "busy", "this account is reserved"), nil)
	p, _ := newPackage(t, fc, attemptGate(OnErrorPass))
	e := runAttempt(t, context.Background(), p, attemptOn("acc_0000000a"))
	if e == nil || e.Status != 429 || e.Code != llm.CodeRateLimit || e.ProviderCode != "busy" || e.RefusedBy != "acme/guard" || !strings.Contains(e.Message, "this account is reserved") {
		t.Fatalf("refusal %+v", e)
	}
	if st := statusOf(p, "pick"); st.Refused != 1 {
		t.Errorf("status %+v", st)
	}
}

func TestAttemptGateFailureFollowsOnError(t *testing.T) {
	for _, kind := range []Failure{Failed, TimedOut, Overloaded} {
		fc := &fakeCaller{}
		fc.fail(kind)
		p, _ := newPackage(t, fc, attemptGate(OnErrorPass))
		if e := runAttempt(t, context.Background(), p, attemptOn("acc_0000000a")); e != nil {
			t.Errorf("kind %d, on_error pass: %+v", kind, e)
		}
		p, _ = newPackage(t, fc, attemptGate(OnErrorRefuse))
		e := runAttempt(t, context.Background(), p, attemptOn("acc_0000000a"))
		if e == nil || e.Status != http.StatusServiceUnavailable || e.RefusedBy != "acme/guard" || !strings.Contains(e.Message, "hook pick") {
			t.Errorf("kind %d, on_error refuse: %+v", kind, e)
		}
	}
}

type oneStream struct {
	events []llm.Event
	i      int
}

func (s *oneStream) Next() llm.Event {
	ev := s.events[min(s.i, len(s.events)-1)]
	s.i++
	return ev
}

func (s *oneStream) Close() {}

func finished() *oneStream {
	return &oneStream{events: []llm.Event{
		{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "r", Model: "m"}},
		{Type: llm.EventItemStart, Index: 0, Item: &llm.ItemStart{Kind: llm.ItemMessage}},
		{Type: llm.EventTextDelta, Index: 0, Delta: "hi"},
		{Type: llm.EventItemEnd, Index: 0},
		{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop}},
	}}
}

func drain(s route.Stream) llm.Event {
	defer s.Close()
	for {
		if ev := s.Next(); ev.Terminal() {
			return ev
		}
	}
}

func routerWithGate(t *testing.T, fc *fakeCaller, served *[]string, accounts ...string) *route.Router {
	t.Helper()
	var list []route.Account
	for i, id := range accounts {
		list = append(list, route.Account{ID: id, Priority: len(accounts) - i, Models: []route.ModelEntry{{Name: "m"}}})
	}
	attempt := func(_ context.Context, _ string, a protocol.Account, _ llm.Request) route.Stream {
		*served = append(*served, a.ID)
		return finished()
	}
	r, err := route.New(route.Config{}, list, attempt, nil)
	if err != nil {
		t.Fatal(err)
	}
	p, _ := newPackage(t, fc, attemptGate(OnErrorRefuse))
	r.UseContributions(contrib.New(p.Steps()))
	return r
}

func TestAttemptGateRefusalMakesTheRouterSkipThatAccount(t *testing.T) {
	const first, second = "acc_aaaaaaaa", "acc_bbbbbbbb"
	fc := &fakeCaller{}
	fc.reply = func(_ context.Context, s seen) (protocol.HookResult, []byte, *Error) {
		if s.call.Account.ID == first {
			return refusal(503, "skip", "skip the first account"), nil, nil
		}
		return protocol.HookResult{Action: protocol.HookContinue}, nil, nil
	}
	var served []string
	r := routerWithGate(t, fc, &served, first, second)
	ev := drain(r.Generate(context.Background(), route.Request{LLM: llm.Request{Model: "m"}}))
	if ev.Type != llm.EventFinish || len(served) != 1 || served[0] != second {
		t.Fatalf("served %v, last event %+v: want the second account used and the first skipped", served, ev)
	}
	var asked []string
	for _, c := range fc.calls() {
		asked = append(asked, c.call.Account.ID)
	}
	if len(asked) != 2 || asked[0] != first || asked[1] != second {
		t.Errorf("the hook was asked about %v, want both accounts in priority order", asked)
	}
}

func TestEveryAccountRefusedByTheGateEndsTheRequestWithTheHooksRefusal(t *testing.T) {
	fc := &fakeCaller{}
	fc.answer(refusal(403, "reserved", "every account is reserved"), nil)
	var served []string
	r := routerWithGate(t, fc, &served, "acc_aaaaaaaa", "acc_bbbbbbbb")
	ev := drain(r.Generate(context.Background(), route.Request{LLM: llm.Request{Model: "m"}}))
	if ev.Type != llm.EventError || ev.Error == nil || len(served) != 0 {
		t.Fatalf("served %v, last event %+v", served, ev)
	}
	if ev.Error.RefusedBy != "acme/guard" || !strings.Contains(ev.Error.Message, "every account is reserved") {
		t.Errorf("error %+v: want the hook's refusal", ev.Error)
	}
}

func TestAttemptTransformSetsReplacesAndRemovesHeaders(t *testing.T) {
	fc := &fakeCaller{}
	fc.answer(protocol.HookResult{Action: protocol.HookContinue, Headers: map[string]string{
		"x-new": "fresh", "X-REPLACED": "after", "x-removed": "",
	}}, nil)
	p, _ := newPackage(t, fc, attemptTransform())
	a := attemptOn("acc_0000000a")
	a.Headers = map[string]string{"X-Replaced": "before", "X-Removed": "old", "X-Kept": "kept"}
	if e := runAttempt(t, context.Background(), p, a); e != nil {
		t.Fatalf("%+v", e)
	}
	want := map[string]string{"X-New": "fresh", "X-Replaced": "after", "X-Removed": "", "X-Kept": "kept"}
	if !maps.Equal(a.Headers, want) {
		t.Errorf("headers %v, want %v", a.Headers, want)
	}
	if st := statusOf(p, "head"); st.Replaced != 1 || st.Errors != 0 {
		t.Errorf("status %+v", st)
	}
}

func TestAttemptTransformSetsHeadersWhenTheAttemptHasNone(t *testing.T) {
	fc := &fakeCaller{}
	fc.answer(protocol.HookResult{Action: protocol.HookContinue, Headers: map[string]string{"X-Test-Hook": "on"}}, nil)
	p, _ := newPackage(t, fc, attemptTransform())
	a := attemptOn("acc_0000000a")
	if e := runAttempt(t, context.Background(), p, a); e != nil || !maps.Equal(a.Headers, map[string]string{"X-Test-Hook": "on"}) {
		t.Fatalf("headers %v, error %+v", a.Headers, e)
	}
}

func TestAttemptTransformRefusesHeadersItMustNotSet(t *testing.T) {
	cases := []struct {
		name    string
		headers map[string]string
		want    string
	}{
		{"Authorization", map[string]string{"Authorization": "Bearer x"}, "carries credentials"},
		{"x-api-key in lower case", map[string]string{"x-api-key": "k"}, "carries credentials"},
		{"a cookie", map[string]string{"Cookie": "a=b"}, "carries credentials"},
		{"a token header", map[string]string{"X-Auth-Token": "t"}, "carries credentials"},
		{"removing a credential header", map[string]string{"Authorization": ""}, "carries credentials"},
		{"Host", map[string]string{"Host": "evil.example"}, "cannot be set"},
		{"Content-Length", map[string]string{"content-length": "5"}, "cannot be set"},
		{"Transfer-Encoding", map[string]string{"Transfer-Encoding": "chunked"}, "cannot be set"},
		{"Connection", map[string]string{"Connection": "close"}, "cannot be set"},
		{"removing Host", map[string]string{"Host": ""}, "cannot be set"},
		{"a name with a space", map[string]string{"X Bad": "v"}, "not a valid header name"},
		{"a value with a line break", map[string]string{"X-A": "a\r\nX-B: c"}, "control character"},
		{"a copy form", map[string]string{"X-A": "$X-B"}, "fixed value"},
		{"the same header twice", map[string]string{"X-A": "1", "x-a": "2"}, "same header"},
		{"a header set and removed", map[string]string{"X-A": "1", "x-a": ""}, "same header"},
		{"a header removed twice", map[string]string{"X-A": "", "x-a": ""}, "same header"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fc := &fakeCaller{}
			answer := maps.Clone(c.headers)
			answer["X-Good"] = "fine"
			fc.answer(protocol.HookResult{Action: protocol.HookContinue, Headers: answer}, nil)
			p, _ := newPackage(t, fc, attemptTransform())
			a := attemptOn("acc_0000000a")
			a.Headers = map[string]string{"X-Kept": "kept"}
			if e := runAttempt(t, context.Background(), p, a); e != nil {
				t.Fatalf("on_error pass refused: %+v", e)
			}
			if !maps.Equal(a.Headers, map[string]string{"X-Kept": "kept"}) {
				t.Errorf("headers %v: none of the refused answer's headers may be set", a.Headers)
			}
			if st := statusOf(p, "head"); st.Errors != 1 || st.Replaced != 0 {
				t.Errorf("status %+v, want one error", st)
			}

			d := attemptTransform()
			d.OnError = OnErrorRefuse
			p, _ = newPackage(t, fc, d)
			e := runAttempt(t, context.Background(), p, attemptOn("acc_0000000a"))
			if e == nil || e.RefusedBy != "acme/guard" || e.Status != http.StatusServiceUnavailable || !strings.Contains(e.Message, c.want) {
				t.Errorf("on_error refuse: %+v, want a refusal that says %q", e, c.want)
			}
		})
	}
}

func TestAttemptGateMayNotSetHeaders(t *testing.T) {
	fc := &fakeCaller{}
	fc.answer(protocol.HookResult{Action: protocol.HookContinue, Headers: map[string]string{"X-A": "b"}}, nil)
	p, _ := newPackage(t, fc, attemptGate(OnErrorPass))
	a := attemptOn("acc_0000000a")
	runAttempt(t, context.Background(), p, a)
	if len(a.Headers) != 0 || statusOf(p, "pick").Errors != 1 {
		t.Errorf("headers %v, status %+v", a.Headers, statusOf(p, "pick"))
	}
}

func TestAttemptTransformFailureLeavesTheAttemptAsItWas(t *testing.T) {
	for _, kind := range []Failure{Failed, TimedOut, Overloaded} {
		fc := &fakeCaller{}
		fc.fail(kind)
		p, _ := newPackage(t, fc, attemptTransform())
		a := attemptOn("acc_0000000a")
		a.Headers = map[string]string{"X-Kept": "kept"}
		if e := runAttempt(t, context.Background(), p, a); e != nil || !maps.Equal(a.Headers, map[string]string{"X-Kept": "kept"}) {
			t.Errorf("kind %d: headers %v, error %+v", kind, a.Headers, e)
		}
	}
}
