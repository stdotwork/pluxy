package route

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

func sessionReq(model, session string) Request {
	return Request{LLM: llm.Request{Model: model}, Tenant: "t", Session: session}
}

func (h *harness) whys(req Request) (whys []string, last llm.Event) {
	req.Attempting = func(a Attempt) { whys = append(whys, a.Account+":"+a.Why) }
	evs := h.run(req)
	return whys, evs[len(evs)-1]
}

func TestSessionPinGoesToItsAccountWhereAffinityWouldNot(t *testing.T) {
	h := newHarness(t, Config{Strategy: StrategyFillFirst}, accts("a", "b")...)
	s1 := sessionReq("m", "s1")
	h.run(s1)
	h.run(s1)
	h.wantAttempts("a", "a")

	h.r.PinSession("s1", "b")
	h.attempts = nil
	for range 3 {
		whys, last := h.whys(s1)
		if last.Type != llm.EventFinish || len(whys) != 1 || whys[0] != "b:"+WhyPinned {
			t.Fatalf("pinned request: attempts %v, last %+v; want b, pinned, served", whys, last)
		}
	}
	h.run(sessionReq("m", "s2"))
	h.wantAttempts("b", "b", "b", "a")

	header := s1
	header.Pin = "a"
	h.attempts = nil
	h.run(header)
	h.wantAttempts("a")
}

func TestSessionPinToAnAccountOutOfQuotaFailsAndNamesThePin(t *testing.T) {
	h := newHarness(t, Config{Strategy: StrategyFillFirst}, accts("a", "b")...)
	h.r.PinSession("s1", "b")
	h.on("b", quotaOut(time.Hour))
	_, last := h.whys(sessionReq("m", "s1"))
	e := last.Error
	if e == nil {
		t.Fatalf("got %+v, want an error", last)
	}
	for _, want := range []string{`session "s1" is pinned to account "` + h.public("b") + `"`, "unpin_session", `pluxy session unpin "s1"`} {
		if !strings.Contains(e.Message, want) {
			t.Errorf("error %q does not say %q", e.Message, want)
		}
	}
	h.wantAttempts("b")

	h.attempts = nil
	_, last = h.whys(sessionReq("m", "s1"))
	if last.Error == nil || last.Error.PinnedAccount != h.public("b") || !strings.Contains(last.Error.Message, "unpin_session") {
		t.Errorf("second request: %+v, want the pin named while b is out", last)
	}
	h.wantAttempts()

	if !h.r.UnpinSession("s1") {
		t.Fatal("UnpinSession = false for a pinned session")
	}
	whys, last := h.whys(sessionReq("m", "s1"))
	if last.Type != llm.EventFinish || len(whys) != 1 || whys[0] == "b:"+WhyPinned || !strings.HasPrefix(whys[0], "a:") {
		t.Errorf("after unpin: attempts %v, last %+v; want a, served", whys, last)
	}
	if h.r.UnpinSession("s1") {
		t.Error("UnpinSession = true for a session no longer pinned")
	}
}

func TestSessionPinLeavesModelsItsAccountDoesNotServe(t *testing.T) {
	h := newHarness(t, Config{Strategy: StrategyFillFirst},
		Account{ID: "a", Models: []ModelEntry{{Name: "m1"}, {Name: "m2"}}},
		Account{ID: "b", Models: []ModelEntry{{Name: "m1"}}})
	h.r.PinSession("s1", "b")
	whys, last := h.whys(sessionReq("m2", "s1"))
	if last.Type != llm.EventFinish || len(whys) != 1 || !strings.HasPrefix(whys[0], "a:") || whys[0] == "a:"+WhyPinned {
		t.Errorf("model b does not serve: attempts %v, last %+v; want a, not pinned, served", whys, last)
	}
	if e := lastError(t, h.run(sessionReq("missing", "s1"))); e.Code != llm.CodeNotFound || e.PinnedAccount != "" {
		t.Errorf("unrelated session pin on an unknown model: %q, pin %q", e.Code, e.PinnedAccount)
	}
	whys, _ = h.whys(sessionReq("m1", "s1"))
	if len(whys) != 1 || whys[0] != "b:"+WhyPinned {
		t.Errorf("model b serves: attempts %v, want b pinned", whys)
	}
}

func TestSessionPinEndsAfterTheSessionIsQuiet(t *testing.T) {
	h := newHarness(t, affinityConfig(t, `{"strategy": "fill-first", "session_affinity": {"ttl_ms": 60000}}`), accts("a", "b")...)
	h.r.PinSession("s1", "b")
	s1 := sessionReq("m", "s1")
	h.now = h.now.Add(50 * time.Second)
	h.run(s1)
	h.now = h.now.Add(50 * time.Second)
	h.run(s1)
	if pins := h.r.SessionPins(); len(pins) != 1 || pins[0].Account != "b" || !pins[0].Expires.Equal(h.now.Add(time.Minute)) {
		t.Errorf("pins while the session is busy = %+v, want b until a minute from its last request", pins)
	}
	h.now = h.now.Add(61 * time.Second)
	if pins := h.r.SessionPins(); len(pins) != 0 {
		t.Errorf("pins after a quiet minute = %+v, want none", pins)
	}
	whys, _ := h.whys(s1)
	h.wantAttempts("b", "b", "a")
	if len(whys) != 1 || whys[0] == "a:"+WhyPinned {
		t.Errorf("after the pin ended: %v, want a request routed as usual", whys)
	}
}

func TestSessionPinEndsWhenItsAccountGoes(t *testing.T) {
	h := newHarness(t, Config{}, accts("a", "b")...)
	h.r.PinSession("s1", "b")
	h.r.PinSession("s2", "a")
	h.r.state.RetainPins(func(id string) bool { return id == "a" })
	pins := h.r.SessionPins()
	if len(pins) != 1 || pins[0].Session != "s2" {
		t.Errorf("pins after b went = %+v, want only s2's", pins)
	}
}

func TestSessionPinsStayBounded(t *testing.T) {
	defer func(n int) { maxPins = n }(maxPins)
	maxPins = 3
	h := newHarness(t, Config{}, accts("a", "b")...)
	for i, s := range []string{"s1", "s2", "s3", "s4"} {
		h.now = h.now.Add(time.Duration(i) * time.Second)
		h.r.PinSession(s, "b")
	}
	pins := h.r.SessionPins()
	if len(pins) != 3 || pins[0].Session != "s2" {
		t.Errorf("pins = %+v, want the newest three", pins)
	}
	h.r.PinSession("s2", "a")
	if pins := h.r.SessionPins(); len(pins) != 3 || pins[0].Account != "a" {
		t.Errorf("pinning again = %+v, want s2 moved to a, still three pins", pins)
	}
}

func TestPlanShowsASessionPin(t *testing.T) {
	h := newHarness(t, Config{Strategy: StrategyFillFirst},
		Account{ID: "a", Models: []ModelEntry{{Name: "m1"}, {Name: "m2"}}},
		Account{ID: "b", Models: []ModelEntry{{Name: "m1"}}})
	h.r.PinSession("s1", "b")
	p := h.r.Plan(context.Background(), PlanRequest{Model: "m1", Session: "s1"})
	if p.SessionPin == nil || p.SessionPin.ID != "b" || p.SessionPin.Account != h.public("b") || !p.SessionPin.Applies || p.Pin != "" {
		t.Fatalf("plan's pin = %+v (account %q), want b, applying", p.SessionPin, p.Pin)
	}
	if len(p.Order) != 1 || p.Order[0].ID != "b" || p.Order[0].Pick != WhyPinned {
		t.Errorf("order = %+v, want only b, pinned", p.Order)
	}
	if len(p.LeftOut) != 1 || p.LeftOut[0].Reason != LeftNotPinned || p.LeftOut[0].Why != "the session is pinned to account "+h.public("b") {
		t.Errorf("left out = %+v, want a, left out by the session's pin", p.LeftOut)
	}
	p = h.r.Plan(context.Background(), PlanRequest{Model: "m2", Session: "s1"})
	if p.SessionPin == nil || p.SessionPin.Applies || len(p.Order) != 1 || p.Order[0].ID != "a" || p.Order[0].Pick == WhyPinned {
		t.Errorf("model b does not serve: pin %+v, order %+v; want the pin shown, not applying, a in order", p.SessionPin, p.Order)
	}
	if p := h.r.Plan(context.Background(), PlanRequest{Model: "m1", Session: "s2"}); p.SessionPin != nil {
		t.Errorf("unpinned session's plan has pin %+v", p.SessionPin)
	}
}

func TestSessionPinLetsAVirtualModelChooseAModelOnlyAnotherAccountServes(t *testing.T) {
	h := newHarness(t, Config{}, modelAccounts()...)
	v := &fakeVirtual{answer: func(protocol.RouteModelRequest) ([]string, json.RawMessage, error) {
		return []string{"small"}, json.RawMessage(`{"n":1}`), nil
	}}
	h.r.UseRouters(&Routers{Models: map[string]VirtualModel{"auto": v}})
	h.r.PinSession("s1", "big-1")
	whys, last := h.whys(sessionReq("auto", "s1"))
	if last.Type != llm.EventFinish || len(whys) != 1 || !strings.HasPrefix(whys[0], "small-") || strings.HasSuffix(whys[0], ":"+WhyPinned) {
		t.Fatalf("attempts %v, last %+v; want a small account, not pinned, served", whys, last)
	}
	if len(v.calls) != 1 || v.accepted != 1 || len(v.rejected) != 0 || len(v.fellBack) != 0 {
		t.Errorf("router asked %d times, accepted %d, rejected %v, fell back %v; want asked once and accepted", len(v.calls), v.accepted, v.rejected, v.fellBack)
	}
	h.whys(sessionReq("auto", "s1"))
	if next := v.calls[len(v.calls)-1]; next.Reason != protocol.RouteContinuation || next.Failed != nil || next.Previous != "small" || string(next.State) != `{"n":1}` {
		t.Errorf("the session's next ask = %+v, want a continuation after small with no failure", next)
	}
}

func TestSessionPinToAQuotaOnlyAccountCoversOnlyItsModels(t *testing.T) {
	h := newHarness(t, Config{},
		Account{ID: "a", Models: []ModelEntry{{Name: "m1"}, {Name: "m2"}}},
		Account{ID: "q", QuotaOnly: true, Models: []ModelEntry{{Name: "m1"}}})
	h.r.PinSession("s1", "q")
	whys, last := h.whys(sessionReq("m2", "s1"))
	if last.Type != llm.EventFinish || len(whys) != 1 || !strings.HasPrefix(whys[0], "a:") || whys[0] == "a:"+WhyPinned {
		t.Errorf("model q does not list: attempts %v, last %+v; want a, not pinned, served", whys, last)
	}
	whys, last = h.whys(sessionReq("m1", "s1"))
	if e := last.Error; len(whys) != 0 || e == nil || e.ProviderCode != "account_quota_only" || !strings.Contains(e.Message, `session "s1" is pinned`) {
		t.Errorf("model q lists: attempts %v, last %+v; want no attempt and the quota-only error naming the pin", whys, last)
	}
	if p := h.r.Plan(context.Background(), PlanRequest{Model: "m2", Session: "s1"}); p.SessionPin == nil || p.SessionPin.Applies || len(p.Order) != 1 || p.Order[0].ID != "a" {
		t.Errorf("plan for m2: pin %+v, order %+v; want the pin not applying and a in order", p.SessionPin, p.Order)
	}
	if p := h.r.Plan(context.Background(), PlanRequest{Model: "m1", Session: "s1"}); p.SessionPin == nil || !p.SessionPin.Applies || len(p.Order) != 0 {
		t.Errorf("plan for m1: pin %+v, order %+v; want the pin applying and no order", p.SessionPin, p.Order)
	}
}

func TestSessionPinToAnAccountTheRouterNoLongerHasIsIgnored(t *testing.T) {
	h := newHarness(t, Config{Strategy: StrategyFillFirst}, accts("a", "b")...)
	h.r.PinSession("s1", "b")
	if err := h.r.SetAccounts(accts("a"), nil); err != nil {
		t.Fatal(err)
	}
	whys, last := h.whys(sessionReq("m", "s1"))
	if last.Type != llm.EventFinish || len(whys) != 1 || whys[0] == "a:"+WhyPinned || !strings.HasPrefix(whys[0], "a:") {
		t.Errorf("attempts %v, last %+v; want a, not pinned, served", whys, last)
	}
	if p := h.r.Plan(context.Background(), PlanRequest{Model: "m", Session: "s1"}); p.SessionPin == nil || p.SessionPin.Applies || len(p.Order) != 1 || p.Order[0].ID != "a" {
		t.Errorf("plan: pin %+v, order %+v; want the pin shown, not applying, a in order", p.SessionPin, p.Order)
	}
}

func TestSessionPinCoversItsSubSessions(t *testing.T) {
	h := newHarness(t, Config{Strategy: StrategyFillFirst}, accts("a", "b")...)
	h.r.PinSession("s1", "b")
	sub := func() Request {
		r := sessionReq("m", "s1-sub")
		r.Parent = func() string { return "s1" }
		return r
	}
	if whys, _ := h.whys(sub()); len(whys) != 1 || whys[0] != "b:"+WhyPinned {
		t.Errorf("sub-session of a pinned session: attempts %v, want b pinned", whys)
	}
	h.r.PinSession("s1-sub", "a")
	if whys, _ := h.whys(sub()); len(whys) != 1 || whys[0] != "a:"+WhyPinned {
		t.Errorf("sub-session pinned itself: attempts %v, want a pinned", whys)
	}
	h.r.UnpinSession("s1-sub")
	h.on("b", quotaOut(time.Hour))
	if _, last := h.whys(sub()); last.Error == nil || !strings.Contains(last.Error.Message, `session "s1" is pinned to account "`+h.public("b")+`"`) {
		t.Errorf("sub-session while b is out: %+v, want the error to name s1's pin", last)
	}
}

func TestSessionPinCoversAVirtualModelsFallbackItsAccountServes(t *testing.T) {
	h := newHarness(t, Config{Strategy: StrategyFillFirst},
		Account{ID: "other", Models: []ModelEntry{{Name: "fb"}}},
		Account{ID: "pinned", Models: []ModelEntry{{Name: "fb"}}})
	v := &fakeVirtual{fallback: "fb", previews: true, answer: func(protocol.RouteModelRequest) ([]string, json.RawMessage, error) {
		return []string{"nobody-serves-this"}, nil, nil
	}}
	h.r.UseRouters(&Routers{Models: map[string]VirtualModel{"auto": v}})
	h.r.PinSession("s1", "pinned")
	if whys, last := h.whys(sessionReq("auto", "s1")); last.Type != llm.EventFinish || len(whys) != 1 || whys[0] != "pinned:"+WhyPinned {
		t.Errorf("attempts %v, last %+v; want the pinned account, which serves the fallback", whys, last)
	}
	if len(v.calls) != 1 || v.accepted != 0 || len(v.rejected) != 1 || len(v.fellBack) != 1 {
		t.Errorf("router asked %d times, accepted %d, rejected %v, fell back %v; want asked once, rejected and fallen back once", len(v.calls), v.accepted, v.rejected, v.fellBack)
	}
	if p := h.r.Plan(context.Background(), PlanRequest{Model: "auto", Session: "s1"}); p.SessionPin == nil || !p.SessionPin.Applies || len(p.Order) != 1 || p.Order[0].ID != "pinned" {
		t.Errorf("plan: pin %+v, order %+v; want the pin applying and only the pinned account", p.SessionPin, p.Order)
	}
}

func TestSessionPinToAQuotaOnlyAccountReadsItsModelListFirst(t *testing.T) {
	h := newHarness(t, Config{},
		Account{ID: "a", Models: []ModelEntry{{Name: "m1"}, {Name: "m2"}}},
		Account{ID: "q", QuotaOnly: true})
	h.r.UseCatalog(func(context.Context, Account, *protocol.Credential) (*protocol.ModelList, *llm.Error) {
		return &protocol.ModelList{Models: []protocol.Model{{ID: "m1"}}}, nil
	})
	h.r.PinSession("s1", "q")
	whys, last := h.whys(sessionReq("m1", "s1"))
	if e := last.Error; len(whys) != 0 || e == nil || e.ProviderCode != "account_quota_only" || !strings.Contains(e.Message, `session "s1" is pinned`) {
		t.Errorf("first request for a model q lists: attempts %v, last %+v; want no attempt and the quota-only error naming the pin", whys, last)
	}
	if whys, last := h.whys(sessionReq("m2", "s1")); last.Type != llm.EventFinish || len(whys) != 1 || whys[0] == "a:"+WhyPinned || !strings.HasPrefix(whys[0], "a:") {
		t.Errorf("model q does not list: attempts %v, last %+v; want a, not pinned, served", whys, last)
	}
}

func TestSessionPinRereadsItsAccountsListBeforeSettingThePinAside(t *testing.T) {
	h := newHarness(t, Config{Strategy: StrategyFillFirst}, extAccts("a", "x", "b", "y")...)
	cat := newCountingCatalog()
	cat.ids["a"], cat.ids["b"] = "new", "old"
	h.r.UseCatalog(cat.read)
	rs := &runningSet{on: map[string]bool{"x": true, "y": true}}
	h.r.UseHold(rs.hold)
	h.listIDs("a")
	h.listIDs("b")
	cat.ids["b"] = "new"
	rs.on["y"] = false
	h.now = h.now.Add(catalogRefresh + catalogRefreshJitter)
	h.r.PinSession("s1", "b")
	if whys, last := h.whys(sessionReq("new", "s1")); last.Type != llm.EventFinish || len(whys) != 1 || whys[0] != "b:"+WhyPinned {
		t.Errorf("attempts %v, last %+v; want b pinned, after reading b's list again", whys, last)
	}
}

func TestSessionPinIsSetAsideForARequestItsAccountsProviderCannotTake(t *testing.T) {
	h := newHarness(t, Config{Strategy: StrategyFillFirst}, extAccts("a", "x", "b", "y")...)
	h.r.PinSession("s1", "b")
	req := sessionReq("m", "s1")
	req.Serves = func(ext, _ string) bool { return ext != "y" }
	req.Only = "only provider x takes it"
	if whys, last := h.whys(req); last.Type != llm.EventFinish || len(whys) != 1 || whys[0] == "a:"+WhyPinned || !strings.HasPrefix(whys[0], "a:") {
		t.Errorf("attempts %v, last %+v; want a, not pinned, served", whys, last)
	}
	req.Pin = "b"
	whys, last := h.whys(req)
	if e := last.Error; len(whys) != 0 || e == nil || e.PinnedAccount != h.public("b") || !strings.Contains(e.Message, req.Only) {
		t.Errorf("explicit pin to an incompatible provider: attempts %v, error %+v", whys, e)
	}
}

func TestSessionPinCheckEndsACancelledRequest(t *testing.T) {
	h := newHarness(t, Config{},
		Account{ID: "a", Models: []ModelEntry{{Name: "m1"}}},
		Account{ID: "q", QuotaOnly: true})
	cat := newCountingCatalog()
	cat.hold.Store(true)
	t.Cleanup(func() { close(cat.release) })
	h.r.UseCatalog(cat.read)
	h.r.PinSession("s1", "q")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var whys []string
	req := sessionReq("m1", "s1")
	req.Attempting = func(a Attempt) { whys = append(whys, a.Account) }
	s := h.r.Generate(ctx, req)
	defer s.Close()
	if ev := s.Next(); len(whys) != 0 || ev.Error == nil || ev.Error.Code != llm.CodeCancelled {
		t.Errorf("attempts %v, first event %+v; want no attempt and a cancelled error", whys, ev)
	}
}

func TestExplicitPinOnCancelledModelLookup(t *testing.T) {
	h := newHarness(t, Config{}, modelAccounts()...)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	req := h.req("big")
	req.Pin = "small-1"
	s := h.r.Generate(ctx, req)
	defer s.Close()
	if e := s.Next().Error; e == nil || e.Code != llm.CodeCancelled || e.PinnedAccount != h.public("small-1") {
		t.Errorf("cancelled request: %+v", e)
	}
	h.wantAttempts()
}

func TestPinnedCooldownScope(t *testing.T) {
	for _, mode := range []string{QuotaUsageLimit, QuotaRetryable} {
		h := newHarness(t, Config{QuotaResponseMode: mode},
			Account{ID: "work", Models: []ModelEntry{{Name: "m"}}},
			Account{ID: "side", Models: []ModelEntry{{Name: "other"}}})
		h.r.PinSession("s", "side")
		h.on("work", quotaOut(time.Hour))
		req := sessionReq("m", "s")
		h.run(req)
		e := lastError(t, h.run(req))
		if e.PinnedAccount != "" || !strings.Contains(strings.ToLower(e.Message), "every account") || strings.Contains(e.Message, "pinned") {
			t.Errorf("%s: irrelevant session pin: %s", mode, e.Message)
		}
		req.Pin = "work"
		e = lastError(t, h.run(req))
		if e.PinnedAccount != h.public("work") || !strings.Contains(e.Message, "pinned account") || strings.Contains(strings.ToLower(e.Message), "every account") || e.Status != 429 || e.RetryAfterMS != time.Hour.Milliseconds() {
			t.Errorf("%s: pinned cooldown: %+v", mode, e)
		}
		h.wantAttempts("work")
	}
}
