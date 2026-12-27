package route

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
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
	if err := h.r.StandIn(t.Context(), claudeExt, "gpt"); !errors.Is(err, ErrNotFailing) {
		t.Fatal("a provider that works took a stand-in")
	}
	h.down(5, serverError)
	out := h.r.state.Outages(h.now)
	if len(out) != 1 || out[0].Provider != claudeExt || len(out[0].Accounts) != 2 || out[0].Unreached || out[0].Status != 500 {
		t.Fatalf("outages %+v, want Claude's on both accounts", out)
	}
	if err := h.r.StandIn(t.Context(), claudeExt, "gpt"); err != nil {
		t.Fatal(err)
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
	if h.r.state.EndStandIn(claudeExt) {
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

func TestAStandInObeysWhoMayUseItsAccountsAndNeverMovesToAnotherKindOfAccount(t *testing.T) {
	plan := Account{ID: "g1", Extension: codexExt, Kind: protocol.CredentialOAuth, Models: []ModelEntry{{Name: "gpt"}}}
	paid := Account{ID: "g2", Extension: codexExt, Kind: protocol.CredentialAPIKey, Models: []ModelEntry{{Name: "gpt"}}}
	keptFor, keptFrom := plan, plan
	keptFor.OnlyFor, keptFrom.NotFor = []string{"codex"}, []string{"claude-code"}
	claude := outageAccounts()[:2]
	for name, tc := range map[string]struct {
		accounts []Account
		caller   Caller
		answers  []string
	}{
		"kept for another tool":                     {[]Account{keptFor, paid}, claudeKey, nil},
		"kept from this tool":                       {[]Account{keptFrom, paid}, claudeKey, nil},
		"kept for this tool":                        {[]Account{keptFor, paid}, codexKey, []string{"g1"}},
		"not on the key's list":                     {[]Account{plan}, friendKey("c1", "c2"), nil},
		"only the paid one is on the key's list":    {[]Account{plan, paid}, friendKey("c1", "c2", "g2"), nil},
		"on the key's list":                         {[]Account{plan, paid}, friendKey("c1", "g1"), []string{"g1"}},
		"the subscription is gone since the choice": {[]Account{paid}, claudeKey, nil},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, noBlocks(Config{}), append(slices.Clone(claude), plan, paid)...)
			h.down(5, serverError)
			if err := h.r.StandIn(t.Context(), claudeExt, "gpt"); err != nil {
				t.Fatal(err)
			}
			h.setAccounts(append(slices.Clone(claude), tc.accounts...)...)
			h.attempts = nil
			h.on("g1", ok())
			h.on("g2", ok())
			evs := h.as(tc.caller, "claude")
			h.wantAttempts(tc.answers...)
			if served := evs[len(evs)-1].Type != llm.EventError; served != (tc.answers != nil) {
				t.Errorf("answered: %v", served)
			}
		})
	}
}

func TestAProvidersOutageReportsItsLatestFailureEveryTime(t *testing.T) {
	s := NewState()
	at := time.Unix(1_700_000_000, 0)
	for i := range 8 {
		id := string(rune('a' + i))
		last := at.Add(time.Duration(i) * time.Second)
		p := &pause{provider: claudeExt, until: last.Add(time.Minute), reason: &llm.Error{Code: llm.CodeUpstream, Status: 500 + i}}
		p.failing.add(id, p.reason, last)
		s.pauses[id] = p
	}
	for range 50 {
		out := s.Outages(at)
		if len(out) != 1 || out[0].Status != 507 || !out[0].LastFailed.Equal(at.Add(7*time.Second)) || !out[0].Since.Equal(at) || len(out[0].Accounts) != 8 {
			t.Fatalf("outages %+v, want one since the first failure that reports the last", out)
		}
	}
}

func TestTheFirstAnswerFromAnotherProviderIsAnnounced(t *testing.T) {
	h := newHarness(t, noBlocks(Config{}), outageAccounts()...)
	h.on("g1", ok())
	h.ask("gpt")
	h.now = h.now.Add(time.Second)
	h.down(5, serverError)
	told := 0
	h.r.state.OnChange(func() { told++ })
	for i, want := range []int{1, 1} {
		h.on("g1", ok())
		h.ask("gpt")
		if told != want {
			t.Fatalf("after answer %d from another provider: told %d times, want %d", i+1, told, want)
		}
	}
	if out := h.r.state.Outages(h.now); len(out) != 1 || !out[0].OthersWork {
		t.Fatalf("outages %+v", out)
	}
}

func TestAnIdleOutageEndsBeforeTheNextOne(t *testing.T) {
	h := newHarness(t, noBlocks(Config{}), outageAccounts()...)
	h.down(5, serverError)
	if err := h.r.StandIn(t.Context(), claudeExt, "gpt"); err != nil {
		t.Fatal(err)
	}
	h.now = h.now.Add(stateIdle + 2*sweepEvery)
	told := 0
	h.r.state.OnChange(func() { told++ })
	h.runOK("gpt")
	if out := h.r.state.Outages(h.now); len(out) != 0 || told != 1 {
		t.Errorf("after idle: outages %+v, notifications %d, want the end of the outage announced", out, told)
	}
	if h.r.state.AnsweredSince(claudeExt, h.now.Add(-2*stateIdle)) {
		t.Error("idle cleanup counted as an answer from Claude")
	}
	h.down(5, serverError)
	if out := h.r.state.Outages(h.now); len(out) != 1 || out[0].StandIn != "" {
		t.Errorf("new outage %+v, want no stand-in", out)
	}
	h.attempts = nil
	wantPaused(t, h.run(h.req("claude")))
	h.wantAttempts()
}

func TestAStandInRemainsWhileAnotherEndpointIsPaused(t *testing.T) {
	s, now := NewState(), time.Unix(1_700_000_000, 0)
	first := &Account{ID: "c1", Extension: claudeExt, upstream: "first"}
	second := &Account{ID: "c2", Extension: claudeExt, upstream: "second"}
	upstreamFails(t, s, first, now, defaultPauseAfter, upstream500)
	if !s.standInWith(claudeExt, Step{Model: "gpt"}) {
		t.Fatal("no stand-in for the first outage")
	}
	upstreamFails(t, s, second, now.Add(stateIdle/2), defaultPauseAfter, upstream500)
	now = now.Add(stateIdle + 2*sweepEvery)
	upstreamFails(t, s, &Account{ID: "other", upstream: "other"}, now, 1, upstream500)
	if out := s.Outages(now); len(out) != 1 || !slices.Equal(out[0].Accounts, []string{"c2"}) || out[0].StandIn != "gpt" {
		t.Fatalf("outages %+v, want only the second endpoint with its stand-in", out)
	}
}

func TestTheFirstRequestAfterIdleSkipsTheExpiredStandIn(t *testing.T) {
	for _, tc := range []struct {
		name                 string
		after                time.Duration
		preview, wantStandIn bool
	}{
		{"at the idle cutoff", 0, true, true},
		{"past the cutoff", time.Nanosecond, false, false},
		{"past the cutoff with preview", 2 * sweepEvery, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, noBlocks(Config{}), outageAccounts()...)
			h.down(5, serverError)
			if err := h.r.StandIn(t.Context(), claudeExt, "gpt"); err != nil {
				t.Fatal(err)
			}
			h.now = h.r.state.Outages(h.now)[0].NextTry.Add(stateIdle + tc.after)
			h.attempts = nil
			if tc.preview {
				told := 0
				h.r.state.OnChange(func() { told++ })
				p := h.r.Plan(t.Context(), PlanRequest{Model: "claude"})
				order, chain := planIDs(p), stepModels(p.Chain)
				if slices.Contains(order, "g1") != tc.wantStandIn || slices.Contains(chain, "gpt") != tc.wantStandIn {
					t.Errorf("preview order %v, chain %v, want stand-in %v", order, chain, tc.wantStandIn)
				}
				if told != 0 || len(h.attempts) != 0 {
					t.Fatalf("preview caused %d notifications and attempts %v", told, h.attempts)
				}
			}
			h.on("c1", serverError())
			h.on("c2", serverError())
			h.on("g1", ok())
			last := h.ask("claude")
			if tc.wantStandIn {
				if last.Type != llm.EventFinish || !slices.Contains(h.attempts, "g1") {
					t.Errorf("attempts %v, want the stand-in to answer", h.attempts)
				}
			} else if len(h.attempts) != 1 || h.attempts[0] == "g1" || last.Error == nil || last.Error.Status != 500 {
				t.Errorf("attempts %v, error %+v, want the original provider's 500", h.attempts, last.Error)
			}
		})
	}
}
