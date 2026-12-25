package route

import (
	"testing"
	"time"

	"github.com/stdotwork/pluxy/sdk/llm"
)

func outageAccounts() []Account {
	return []Account{
		{ID: "c1", Extension: claudeExt, Models: []ModelEntry{{Name: "claude"}}},
		{ID: "c2", Extension: claudeExt, Models: []ModelEntry{{Name: "claude"}}},
		{ID: "g1", Extension: codexExt, Models: []ModelEntry{{Name: "gpt"}}},
	}
}

func (h *harness) ask(model string) llm.Event {
	h.t.Helper()
	evs := h.run(h.req(model))
	return evs[len(evs)-1]
}

func (h *harness) down(n int, reply func() script) {
	h.t.Helper()
	for range n {
		h.on("c1", reply())
		h.on("c2", reply())
		if last := h.ask("claude"); last.Type != llm.EventError {
			h.t.Fatalf("served: %+v", last)
		}
		h.now = h.now.Add(incidentWindow)
	}
}

func TestAStandInAnswersWhileAProviderFailsAndEndsWhenItAnswers(t *testing.T) {
	h := newHarness(t, noBlocks(Config{}), outageAccounts()...)
	h.on("g1", ok())
	h.ask("gpt")
	if h.r.state.StandIn(claudeExt, "gpt") {
		t.Fatal("a provider that works took a stand-in")
	}
	h.down(5, serverError)
	out := h.r.state.Outages(h.now)
	if len(out) != 1 || out[0].Provider != claudeExt || len(out[0].Accounts) != 2 || out[0].Unreached || out[0].Status != 500 {
		t.Fatalf("outages %+v, want Claude's on both accounts", out)
	}
	if !h.r.state.StandIn(claudeExt, "gpt") {
		t.Fatal("no stand-in taken")
	}
	h.attempts = nil
	h.on("g1", ok())
	if last := h.ask("claude"); last.Type == llm.EventError {
		t.Fatalf("the stand-in did not answer: %+v", last.Error)
	}
	h.wantAttempts("g1")
	h.now = h.now.Add(pauseFor)
	h.on("c1", serverError())
	h.on("c2", serverError())
	h.on("g1", ok())
	if last := h.ask("claude"); last.Type == llm.EventError {
		t.Fatalf("a trial that failed reached the tool: %+v", last.Error)
	}
	h.now = h.now.Add(2 * pauseFor)
	h.on("c1", ok())
	h.on("c2", ok())
	h.ask("claude")
	if out := h.r.state.Outages(h.now); len(out) != 0 {
		t.Fatalf("after Claude answered: %+v", out)
	}
	if h.r.state.StandIn(claudeExt, "") {
		t.Error("the stand-in outlived the outage")
	}
}

func TestAnUnreachableProviderSaysWhetherOthersWork(t *testing.T) {
	h := newHarness(t, noBlocks(Config{}), outageAccounts()...)
	h.onAttempt = func(string) { h.now = h.now.Add(time.Second) }
	h.down(5, unreachable)
	if out := h.r.state.Outages(h.now); len(out) != 1 || !out[0].Unreached || out[0].OthersWork {
		t.Fatalf("with nothing answering: %+v", out)
	}
	h.now = h.now.Add(time.Millisecond)
	h.on("g1", ok())
	h.ask("gpt")
	if out := h.r.state.Outages(h.now); len(out) != 1 || !out[0].OthersWork {
		t.Fatalf("with Codex answering: %+v", out)
	}
}

func TestLimitsAndSignInsAreNoOutage(t *testing.T) {
	for _, e := range []llm.Error{
		{Code: llm.CodeQuota, Status: 429, Scope: llm.ScopeCredential},
		{Code: llm.CodeAuth, Status: 401, Scope: llm.ScopeCredential},
		{Code: llm.CodeRateLimit, Status: 429, Scope: llm.ScopeModel},
	} {
		h := newHarness(t, noBlocks(Config{}), outageAccounts()...)
		for range 8 {
			h.on("c1", fail(e))
			h.on("c2", fail(e))
			h.ask("claude")
		}
		if out := h.r.state.Outages(h.now); len(out) != 0 {
			t.Errorf("%s: %+v", e.Code, out)
		}
	}
}
