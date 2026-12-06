package route

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

type fakeStrategy struct {
	name      string
	calls     []protocol.RouteStrategyRequest
	answer    func(protocol.RouteStrategyRequest) ([]string, time.Duration, error)
	fallbacks int
}

func (s *fakeStrategy) Name() string { return s.name }

func (s *fakeStrategy) Order(_ context.Context, req protocol.RouteStrategyRequest) ([]string, time.Duration, error) {
	s.calls = append(s.calls, req)
	return s.answer(req)
}

func (s *fakeStrategy) Fallback(string) { s.fallbacks++ }

type fakeVirtual struct {
	name     string
	accepted int
	calls    []protocol.RouteModelRequest
	answer   func(protocol.RouteModelRequest) ([]string, json.RawMessage, error)
	fallback string
	prompt   bool
	fellBack []string
	rejected []string
}

func (v *fakeVirtual) Name() string {
	if v.name != "" {
		return v.name
	}
	return "acme/auto/auto"
}
func (v *fakeVirtual) Title() string         { return "Auto" }
func (v *fakeVirtual) Summary() string       { return "Picks a model." }
func (v *fakeVirtual) Package() string       { return "acme/auto" }
func (v *fakeVirtual) PackageTitle() string  { return "Acme auto" }
func (v *fakeVirtual) FallbackModel() string { return v.fallback }
func (v *fakeVirtual) NeedsPrompt() bool     { return v.prompt }
func (v *fakeVirtual) Fallback(why string)   { v.fellBack = append(v.fellBack, why) }
func (v *fakeVirtual) Rejected(why string)   { v.rejected = append(v.rejected, why) }
func (v *fakeVirtual) Accepted()             { v.accepted++ }
func (v *fakeVirtual) Targets(_ context.Context, req protocol.RouteModelRequest) ([]string, json.RawMessage, error) {
	v.calls = append(v.calls, req)
	return v.answer(req)
}

func last(order ...string) func(protocol.RouteStrategyRequest) ([]string, time.Duration, error) {
	return func(protocol.RouteStrategyRequest) ([]string, time.Duration, error) { return order, 0, nil }
}

func (h *harness) public(id string) string { return h.r.state.PublicID(id) }

func TestExtensionStrategyPicksTheAccount(t *testing.T) {
	h := newHarness(t, Config{Strategy: "acme/pace/weekly"}, accts("a", "b", "c")...)
	s := &fakeStrategy{name: "acme/pace/weekly"}
	s.answer = func(protocol.RouteStrategyRequest) ([]string, time.Duration, error) {
		return []string{"acc_unknown", h.public("c"), h.public("a")}, 0, nil
	}
	h.r.UseRouters(&Routers{Strategy: s})
	h.runOK("m")
	h.runOK("m")
	h.wantAttempts("c", "c")
	if len(s.calls) != 2 {
		t.Fatalf("strategy calls = %d, want 2", len(s.calls))
	}
	req := s.calls[0]
	if req.Reason != protocol.RouteFirst || req.Model != "m" || len(req.Candidates) != 3 {
		t.Fatalf("request = %+v", req)
	}
	ids := []string{}
	for _, c := range req.Candidates {
		ids = append(ids, c.ID)
	}
	if !slices.Equal(ids, []string{h.public("a"), h.public("b"), h.public("c")}) {
		t.Errorf("candidate ids = %v", ids)
	}
}

func TestStrategySeesOnlyTheTopPriorityAccountsAndIsSkippedForOne(t *testing.T) {
	accounts := accts("a", "b", "c")
	accounts[0].Priority = 1
	h := newHarness(t, Config{Strategy: "acme/pace/weekly"}, accounts...)
	s := &fakeStrategy{name: "acme/pace/weekly", answer: last()}
	h.r.UseRouters(&Routers{Strategy: s})
	h.runOK("m")
	h.wantAttempts("a")
	if len(s.calls) != 0 {
		t.Errorf("the strategy was asked about one candidate: %+v", s.calls)
	}
}

func TestStrategyFailureFallsBackToTheBuiltIn(t *testing.T) {
	h := newHarness(t, Config{Strategy: "acme/pace/weekly"}, accts("a", "b")...)
	s := &fakeStrategy{name: "acme/pace/weekly", answer: func(protocol.RouteStrategyRequest) ([]string, time.Duration, error) {
		return nil, 0, errors.New("timed out")
	}}
	h.r.UseRouters(&Routers{Strategy: s})
	h.runOK("m")
	h.runOK("m")
	if len(h.attempts) != 2 || s.fallbacks != 2 {
		t.Fatalf("attempts %v, fallbacks %d", h.attempts, s.fallbacks)
	}
}

func TestStrategyOrderIsReusedWhileValidAndTheCandidatesStayTheSame(t *testing.T) {
	h := newHarness(t, Config{Strategy: "acme/pace/weekly"}, accts("a", "b")...)
	s := &fakeStrategy{name: "acme/pace/weekly"}
	s.answer = func(protocol.RouteStrategyRequest) ([]string, time.Duration, error) {
		return []string{h.public("b")}, 2 * time.Second, nil
	}
	h.r.UseRouters(&Routers{Strategy: s})
	h.runOK("m")
	h.runOK("m")
	if len(s.calls) != 1 {
		t.Fatalf("calls within valid_ms = %d, want 1", len(s.calls))
	}
	h.now = h.now.Add(3 * time.Second)
	h.runOK("m")
	if len(s.calls) != 2 {
		t.Fatalf("calls after valid_ms = %d, want 2", len(s.calls))
	}
	h.wantAttempts("b", "b", "b")
}

func TestStrategyIsAskedAgainOnRetryWithTheFailure(t *testing.T) {
	h := newHarness(t, Config{Strategy: "acme/pace/weekly"}, accts("a", "b", "c")...)
	s := &fakeStrategy{name: "acme/pace/weekly"}
	s.answer = func(req protocol.RouteStrategyRequest) ([]string, time.Duration, error) {
		ids := []string{}
		for _, c := range req.Candidates {
			ids = append(ids, c.ID)
		}
		slices.Reverse(ids)
		return ids, 5 * time.Second, nil
	}
	h.r.UseRouters(&Routers{Strategy: s})
	h.on("c", rateLimited(time.Minute))
	h.runOK("m")
	h.wantAttempts("c", "b")
	if len(s.calls) != 2 {
		t.Fatalf("calls = %d, want 2", len(s.calls))
	}
	retry := s.calls[1]
	if retry.Reason != protocol.RouteRetry || retry.Failed == nil || retry.Failed.Account != h.public("c") || retry.Failed.Code != llm.CodeRateLimit {
		t.Errorf("retry request = %+v failed %+v", retry, retry.Failed)
	}
	if len(retry.Candidates) != 2 {
		t.Errorf("retry candidates = %d, want 2", len(retry.Candidates))
	}
}

func TestAnAffineRequestDoesNotAskTheStrategy(t *testing.T) {
	h := newHarness(t, Config{Strategy: "acme/pace/weekly"}, accts("a", "b")...)
	s := &fakeStrategy{name: "acme/pace/weekly"}
	s.answer = func(protocol.RouteStrategyRequest) ([]string, time.Duration, error) {
		return []string{h.public("b")}, 0, nil
	}
	h.r.UseRouters(&Routers{Strategy: s})
	req := Request{LLM: llm.Request{Model: "m"}, Tenant: "t", Session: "s1"}
	for range 3 {
		if evs := h.run(req); evs[len(evs)-1].Type != llm.EventFinish {
			t.Fatal("request failed")
		}
	}
	h.wantAttempts("b", "b", "b")
	if len(s.calls) != 1 {
		t.Errorf("strategy calls = %d, want 1 (only the first, unbound request)", len(s.calls))
	}
}

func TestAMissingExtensionStrategyRoutesWithTheDefault(t *testing.T) {
	if err := (&Config{Strategy: "acme/pace/weekly"}).Validate(); err != nil {
		t.Fatal(err)
	}
	if err := (&Config{Strategy: "weekly"}).Validate(); err == nil {
		t.Fatal("an unknown built-in name was accepted")
	}
	h := newHarness(t, Config{Strategy: "acme/pace/weekly"}, accts("a", "b")...)
	h.runOK("m")
	h.runOK("m")
	if len(h.attempts) != 2 {
		t.Fatalf("attempts %v", h.attempts)
	}
	if h.r.picker.strategy != DefaultBuiltin() {
		t.Errorf("picker strategy %q, want %q", h.r.picker.strategy, DefaultBuiltin())
	}
}

func modelAccounts() []Account {
	return []Account{
		{ID: "big-1", Models: []ModelEntry{{Name: "big"}}},
		{ID: "small-1", Models: []ModelEntry{{Name: "small"}}},
		{ID: "small-2", Models: []ModelEntry{{Name: "small"}}},
	}
}

func TestVirtualModelRoutesToItsTargets(t *testing.T) {
	h := newHarness(t, Config{}, modelAccounts()...)
	v := &fakeVirtual{answer: func(protocol.RouteModelRequest) ([]string, json.RawMessage, error) {
		return []string{"small", "big"}, json.RawMessage(`{"model":"small"}`), nil
	}}
	h.r.UseRouters(&Routers{Models: map[string]VirtualModel{"auto": v}})
	var seen []Attempt
	req := h.req("auto")
	req.Attempting = func(a Attempt) { seen = append(seen, a) }
	h.on("small-1", rateLimited(time.Minute))
	h.on("small-2", rateLimited(time.Minute))
	evs := h.run(req)
	if evs[len(evs)-1].Type != llm.EventFinish {
		t.Fatalf("request failed: %+v", evs[len(evs)-1].Error)
	}
	h.wantAttempts("small-1", "small-2", "big-1")
	if seen[len(seen)-1].Model != "big" || seen[0].Model != "small" {
		t.Errorf("attempt models = %+v", seen)
	}
	if v.calls[0].Reason != protocol.RouteUser || v.calls[0].Prompt != "" {
		t.Errorf("router request = %+v", v.calls[0])
	}
}

func TestVirtualModelSessionStateAndReasons(t *testing.T) {
	h := newHarness(t, Config{}, modelAccounts()...)
	n := 0
	v := &fakeVirtual{prompt: true, answer: func(req protocol.RouteModelRequest) ([]string, json.RawMessage, error) {
		n++
		return []string{"small"}, json.RawMessage(`{"n":` + string(rune('0'+n)) + `}`), nil
	}}
	h.r.UseRouters(&Routers{Models: map[string]VirtualModel{"auto": v}})
	req := Request{LLM: llm.Request{Model: "auto", Items: []llm.Item{
		{Type: llm.ItemMessage, Role: llm.RoleUser, Content: []llm.Part{{Type: llm.PartText, Text: "first"}}},
		{Type: llm.ItemMessage, Role: llm.RoleAssistant, Content: []llm.Part{{Type: llm.PartText, Text: "reply"}}},
		{Type: llm.ItemMessage, Role: llm.RoleUser, Content: []llm.Part{{Type: llm.PartText, Text: "plan it"}}},
	}}, Tenant: "t", Session: "s"}
	h.run(req)
	h.on("small-1", fail(llm.Error{Code: llm.CodeInvalidRequest, Status: 400, Message: "bad"}))
	h.on("small-2", fail(llm.Error{Code: llm.CodeInvalidRequest, Status: 400, Message: "bad"}))
	h.run(req)
	h.run(req)
	if len(v.calls) != 3 {
		t.Fatalf("router calls = %d", len(v.calls))
	}
	first, second, third := v.calls[0], v.calls[1], v.calls[2]
	if first.Reason != protocol.RouteUser || first.Prompt != "plan it" || len(first.State) != 0 {
		t.Errorf("first = %+v", first)
	}
	if second.Reason != protocol.RouteContinuation || second.Previous != "small" || string(second.State) != `{"n":1}` {
		t.Errorf("second = %+v state %s", second, second.State)
	}
	if third.Reason != protocol.RouteRetry || third.Failed == nil || third.Failed.Code != llm.CodeInvalidRequest || string(third.State) != `{"n":2}` {
		t.Errorf("third = %+v failed %+v", third, third.Failed)
	}
	other := req
	other.Session = ""
	h.run(other)
	if v.calls[3].Reason != protocol.RouteUser || len(v.calls[3].State) != 0 {
		t.Errorf("no session: %+v", v.calls[3])
	}
}

func TestVirtualModelFailureNamesThePackage(t *testing.T) {
	for _, tc := range []struct {
		name   string
		answer func(protocol.RouteModelRequest) ([]string, json.RawMessage, error)
		want   string
	}{
		{"error", func(protocol.RouteModelRequest) ([]string, json.RawMessage, error) {
			return nil, nil, errors.New("the package's program is not running")
		}, "the package's program is not running"},
		{"unserved", func(protocol.RouteModelRequest) ([]string, json.RawMessage, error) {
			return []string{"nope"}, nil, nil
		}, `it named "nope", which no account serves`},
		{"virtual", func(protocol.RouteModelRequest) ([]string, json.RawMessage, error) {
			return []string{"auto"}, nil, nil
		}, "a virtual model routes only to real models"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, Config{}, modelAccounts()...)
			v := &fakeVirtual{answer: tc.answer}
			h.r.UseRouters(&Routers{Models: map[string]VirtualModel{"auto": v}})
			evs := h.run(h.req("auto"))
			e := evs[len(evs)-1].Error
			if e == nil || e.ProviderCode != routerFailed || e.Status != 503 || !strings.Contains(e.Message, "acme/auto") || !strings.Contains(e.Message, tc.want) {
				t.Fatalf("error = %+v", e)
			}
			if len(h.attempts) != 0 {
				t.Errorf("attempts %v", h.attempts)
			}
		})
	}
}

func TestVirtualModelFallbackModel(t *testing.T) {
	h := newHarness(t, Config{}, modelAccounts()...)
	v := &fakeVirtual{fallback: "big", answer: func(protocol.RouteModelRequest) ([]string, json.RawMessage, error) {
		return nil, nil, errors.New("down")
	}}
	h.r.UseRouters(&Routers{Models: map[string]VirtualModel{"auto": v}})
	h.runOK("auto")
	h.wantAttempts("big-1")
	if len(v.fellBack) != 1 {
		t.Errorf("fallbacks = %v", v.fellBack)
	}
}

func TestVirtualModelsAreListedUnlessARealModelOrChainHasTheName(t *testing.T) {
	h := newHarness(t, Config{Chains: map[string][]Step{"fast": {{Model: "small"}}}}, modelAccounts()...)
	v := &fakeVirtual{}
	h.r.UseRouters(&Routers{Models: map[string]VirtualModel{"auto": v, "big": v, "fast": v}})
	var names []string
	for _, m := range h.r.ServedModels(context.Background()) {
		names = append(names, m.ID)
		if m.ID == "auto" && (!m.Virtual || m.Extension != "acme/auto" || len(m.Accounts) != 0) {
			t.Errorf("auto = %+v", m)
		}
	}
	if !slices.Equal(names, []string{"auto", "big", "fast", "small"}) {
		t.Errorf("names = %v", names)
	}
	h.runOK("big")
	h.wantAttempts("big-1")
	if len(v.calls) != 0 {
		t.Errorf("a real model's request went to the router")
	}
	if p := h.r.Plan(context.Background(), PlanRequest{Model: "auto"}); p.Virtual != "acme/auto/auto" || p.Strategy != "" || p.Affinity || len(p.Order) != 0 {
		t.Errorf("plan = %+v", p)
	}
}

func TestTokenCountsLeaveTheSessionAlone(t *testing.T) {
	h := newHarness(t, Config{}, modelAccounts()...)
	v := &fakeVirtual{answer: func(protocol.RouteModelRequest) ([]string, json.RawMessage, error) {
		return []string{"small"}, json.RawMessage(`{"x":1}`), nil
	}}
	h.r.UseRouters(&Routers{Models: map[string]VirtualModel{"auto": v}})
	count := Request{LLM: llm.Request{Model: "auto"}, Tenant: "t", Session: "s", Count: true}
	h.run(count)
	h.run(Request{LLM: llm.Request{Model: "auto"}, Tenant: "t", Session: "s"})
	if v.calls[1].Reason != protocol.RouteUser {
		t.Errorf("after a count the reason is %q, want user", v.calls[1].Reason)
	}
}

func TestLastUserTextIsClipped(t *testing.T) {
	long := strings.Repeat("é", protocol.MaxRoutePrompt)
	got := lastUserText(llm.Request{Items: []llm.Item{{Type: llm.ItemMessage, Role: llm.RoleUser, Content: []llm.Part{{Type: llm.PartText, Text: long}}}}})
	if len(got) > protocol.MaxRoutePrompt || !strings.HasPrefix(long, got) || len(got) < protocol.MaxRoutePrompt-1 {
		t.Errorf("clipped to %d bytes", len(got))
	}
}

func TestOneTargetThatIsAChainOrVirtualFailsTheWholeAnswer(t *testing.T) {
	for _, bad := range []string{"auto", "fast"} {
		h := newHarness(t, Config{Chains: map[string][]Step{"fast": {{Model: "small"}}}}, modelAccounts()...)
		v := &fakeVirtual{answer: func(protocol.RouteModelRequest) ([]string, json.RawMessage, error) {
			return []string{"small", bad}, nil, nil
		}}
		h.r.UseRouters(&Routers{Models: map[string]VirtualModel{"auto": v}})
		evs := h.run(h.req("auto"))
		if e := evs[len(evs)-1].Error; e == nil || e.ProviderCode != routerFailed || len(v.rejected) != 1 || v.accepted != 0 {
			t.Fatalf("%s: error %+v rejected %v accepted %d", bad, e, v.rejected, v.accepted)
		}
		if len(h.attempts) != 0 {
			t.Errorf("%s: attempts %v", bad, h.attempts)
		}
	}
}

func TestAnUnservedTargetIsDroppedWhenAnotherIsServed(t *testing.T) {
	h := newHarness(t, Config{}, modelAccounts()...)
	v := &fakeVirtual{answer: func(protocol.RouteModelRequest) ([]string, json.RawMessage, error) {
		return []string{"nope", "big"}, nil, nil
	}}
	h.r.UseRouters(&Routers{Models: map[string]VirtualModel{"auto": v}})
	h.runOK("auto")
	h.wantAttempts("big-1")
	if v.accepted != 1 || len(v.rejected) != 0 {
		t.Errorf("accepted %d rejected %v", v.accepted, v.rejected)
	}
}

func TestSessionStateStaysWithTheRouterThatWroteIt(t *testing.T) {
	h := newHarness(t, Config{}, modelAccounts()...)
	answer := func(protocol.RouteModelRequest) ([]string, json.RawMessage, error) {
		return []string{"small"}, json.RawMessage(`{"prompt":"private task"}`), nil
	}
	old := &fakeVirtual{name: "z/old/auto", prompt: true, answer: answer}
	h.r.UseRouters(&Routers{Models: map[string]VirtualModel{"auto": old}})
	req := Request{LLM: llm.Request{Model: "auto"}, Tenant: "t", Session: strings.Repeat("s", 1<<20)}
	h.run(req)
	taker := &fakeVirtual{name: "a/new/auto", answer: answer}
	h.r.UseRouters(&Routers{Models: map[string]VirtualModel{"auto": taker}})
	h.run(req)
	if got := taker.calls[0]; len(got.State) != 0 || got.Reason != protocol.RouteUser || got.Previous != "" {
		t.Errorf("the new package got %+v state %s", got, got.State)
	}
	for k := range h.r.state.routerSessions().m {
		if len(k.tenant)+len(k.router)+len(k.model) > 64 {
			t.Errorf("a session key holds %d bytes of text", len(k.tenant)+len(k.router)+len(k.model))
		}
	}
}
