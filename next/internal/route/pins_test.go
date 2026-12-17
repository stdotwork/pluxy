package route

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/llm"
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
	if last.Error == nil || !strings.Contains(last.Error.Message, "unpin_session") {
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
