package route

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

func planned(p Plan) []chosen {
	var out []chosen
	for _, s := range p.Order {
		out = append(out, chosen{s.ID, s.Pick})
	}
	return out
}

func TestPlanIsTheOrderARequestTries(t *testing.T) {
	weight := func(id string, w int) Account { return Account{ID: id, Weight: &w} }
	priority := func(id string, p int) Account { return Account{ID: id, Priority: p} }
	cases := []struct {
		name     string
		cfg      Config
		accounts []Account
		model    string
		pin      string
		setup    func(h *harness)
		session  string
		routers  *Routers
	}{
		{"round robin in priority groups", Config{}, []Account{priority("a", 0), priority("b", 0), priority("c", 5), priority("d", 5), priority("e", 1)}, "m", "", nil, "", nil},
		{"fill first", Config{Strategy: StrategyFillFirst}, []Account{priority("a", 1), priority("b", 0), priority("c", 1)}, "m", "", nil, "", nil},
		{"weighted", Config{Strategy: StrategyWeighted}, []Account{weight("a", 3), weight("b", 1), weight("c", 2), weight("z", 0)}, "m", "", nil, "", nil},
		{"least active", Config{Strategy: StrategyLeastActive}, accts("a", "b", "c"), "m", "", nil, "", nil},
		{"one account cooling", Config{}, accts("a", "b", "c"), "m", "", func(h *harness) {
			h.on("b", rateLimited(time.Hour))
			h.r.state.failure(h.account("b"), "m", 0, &llm.Error{Code: llm.CodeRateLimit, RetryAfterMS: time.Hour.Milliseconds()}, h.now, 0)
		}, "", nil},
		{"a chain", Config{Chains: map[string][]Step{"big": {{Model: "m1"}, {Model: "m2", Accounts: []string{"c"}}}}},
			[]Account{{ID: "a", Models: []ModelEntry{{Name: "m1"}}}, {ID: "b", Models: []ModelEntry{{Name: "m1"}}}, {ID: "c", Models: []ModelEntry{{Name: "m2"}}}},
			"big", "", nil, "", nil},
		{"pinned", Config{}, accts("a", "b", "c"), "m", "b", nil, "", nil},
		{"subscriptions before keys", Config{}, []Account{apiKey("key", 0), oauth("sub1"), oauth("sub2")}, "m", "", nil, "", nil},
		{"a session's bound account", Config{}, accts("a", "b", "c"), "m", "", func(h *harness) {
			h.run(Request{LLM: llm.Request{Model: "m"}, Tenant: "client", Session: "s1"})
			h.runOK("m")
		}, "s1", nil},
		{"a session bound to an account that is cooling", Config{}, accts("a", "b", "c"), "m", "", func(h *harness) {
			h.run(Request{LLM: llm.Request{Model: "m"}, Tenant: "client", Session: "s1"})
			bound := h.attempts[len(h.attempts)-1]
			h.r.state.failure(h.account(bound), "m", 0, &llm.Error{Code: llm.CodeRateLimit, RetryAfterMS: time.Hour.Milliseconds()}, h.now, 0)
		}, "s1", nil},
		{"a pinned session", Config{}, accts("a", "b", "c"), "m", "c", func(h *harness) {
			h.run(Request{LLM: llm.Request{Model: "m"}, Tenant: "client", Session: "s1", Pin: "c"})
		}, "s1", nil},
		{"a session with no binding", Config{}, accts("a", "b", "c"), "m", "", nil, "s2", nil},
		{"a package strategy", Config{Strategy: "acme/pace/reverse"}, accts("a", "b", "c"), "m", "", func(h *harness) {
			h.r.UseRouters(&Routers{Strategy: &fakeStrategy{name: "acme/pace/reverse", previews: true, answer: reversed}})
		}, "", nil},
		{"a package strategy that answers no previews", Config{Strategy: "acme/pace/reverse"}, accts("a", "b", "c"), "m", "", func(h *harness) {
			h.r.UseRouters(&Routers{Strategy: &fakeStrategy{name: "acme/pace/reverse", answer: func(protocol.RouteStrategyRequest) ([]string, time.Duration, error) {
				return nil, 0, errors.New("down")
			}}})
		}, "", nil},
		{"a virtual model", Config{}, modelAccounts(), "auto", "", nil, "", &Routers{Models: map[string]VirtualModel{"auto": &fakeVirtual{previews: true,
			answer: func(protocol.RouteModelRequest) ([]string, json.RawMessage, error) {
				return []string{"small", "big"}, nil, nil
			}}}}},
		{"a virtual model's fallback", Config{}, modelAccounts(), "auto", "", nil, "", &Routers{Models: map[string]VirtualModel{"auto": &fakeVirtual{previews: true, fallback: "small",
			answer: func(protocol.RouteModelRequest) ([]string, json.RawMessage, error) {
				return nil, nil, errors.New("down")
			}}}}},
		{"a session pinned to an account", Config{}, accts("a", "b", "c"), "m", "", pinS1("b"), "s1", nil},
		{"a session pinned to an account the router no longer has", Config{}, accts("a", "b", "c"), "m", "", func(h *harness) {
			h.r.PinSession("s1", "b")
			if err := h.r.SetAccounts(accts("a", "c"), nil); err != nil {
				h.t.Fatal(err)
			}
		}, "s1", nil},
		{"a session pinned to a quota-only account, for a model it does not list", Config{}, append(accts("a", "b"), quotaOnlyAccount("q", "other")), "m", "", pinS1("q"), "s1", nil},
		{"a session pinned to a quota-only account, for a model it lists", Config{}, append(accts("a", "b"), quotaOnlyAccount("q", "m")), "m", "", pinS1("q"), "s1", nil},
		{"a session pinned to an account a virtual model's choice runs on", Config{}, modelAccounts(), "auto", "", pinS1("big-1"), "s1", &Routers{Models: map[string]VirtualModel{"auto": &fakeVirtual{previews: true,
			answer: func(protocol.RouteModelRequest) ([]string, json.RawMessage, error) {
				return []string{"small", "big"}, nil, nil
			}}}}},
		{"a session pinned to an account a virtual model's choice does not run on", Config{}, modelAccounts(), "auto", "", pinS1("big-1"), "s1", &Routers{Models: map[string]VirtualModel{"auto": &fakeVirtual{previews: true,
			answer: func(protocol.RouteModelRequest) ([]string, json.RawMessage, error) {
				return []string{"small"}, nil, nil
			}}}}},
		{"a session pinned to an account a virtual model's fallback runs on, when the router names a model no account serves", Config{}, modelAccounts(), "auto", "", pinS1("small-2"), "s1", &Routers{Models: map[string]VirtualModel{"auto": &fakeVirtual{previews: true, fallback: "small",
			answer: func(protocol.RouteModelRequest) ([]string, json.RawMessage, error) {
				return []string{"nobody-serves-this"}, nil, nil
			}}}}},
		{"a session pinned to an account a virtual model's fallback runs on, when the router's choice runs on another account", Config{}, modelAccounts(), "auto", "", pinS1("big-1"), "s1", &Routers{Models: map[string]VirtualModel{"auto": &fakeVirtual{previews: true, fallback: "big",
			answer: func(protocol.RouteModelRequest) ([]string, json.RawMessage, error) {
				return []string{"small"}, nil, nil
			}}}}},
		{"a session pinned to an account a virtual model's fallback does not run on", Config{}, modelAccounts(), "auto", "", pinS1("big-1"), "s1", &Routers{Models: map[string]VirtualModel{"auto": &fakeVirtual{previews: true, fallback: "small",
			answer: func(protocol.RouteModelRequest) ([]string, json.RawMessage, error) {
				return nil, nil, errors.New("down")
			}}}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			for turn := range 4 {
				h := newHarness(t, c.cfg, c.accounts...)
				if c.routers != nil {
					h.r.UseRouters(c.routers)
				}
				for range turn {
					h.runOK(c.model)
				}
				if c.setup != nil {
					c.setup(h)
				}
				p := h.r.Plan(context.Background(), PlanRequest{Model: c.model, Pin: c.pin, Session: c.session})
				for _, a := range h.r.accounts {
					h.on(a.ID, rateLimited(time.Hour))
				}
				req := h.req(c.model)
				req.Pin, req.Tenant, req.Session = c.pin, "client", c.session
				if got, want := planned(p), h.runWhy(req); !slices.Equal(got, want) {
					t.Errorf("turn %d: plan %v, the request tried %v", turn, got, want)
				}
			}
		})
	}
}

func pinS1(account string) func(h *harness) {
	return func(h *harness) { h.r.PinSession("s1", account) }
}

func reversed(req protocol.RouteStrategyRequest) ([]string, time.Duration, error) {
	var ids []string
	for _, c := range slices.Backward(req.Candidates) {
		ids = append(ids, c.ID)
	}
	return ids, 0, nil
}

func oauth(id string) Account {
	return Account{ID: id, Extension: claudeExt, Models: []ModelEntry{{Name: "m"}}, Kind: protocol.CredentialOAuth}
}

func (h *harness) account(id string) *Account {
	i := slices.IndexFunc(h.r.known, func(a *Account) bool { return a.ID == id })
	return h.r.known[i]
}

func leftOutBy(p Plan, id string) (PlanLeftOut, bool) {
	i := slices.IndexFunc(p.LeftOut, func(l PlanLeftOut) bool { return l.ID == id })
	if i < 0 {
		return PlanLeftOut{}, false
	}
	return p.LeftOut[i], true
}

func TestPlanSaysWhyEachAccountIsLeftOut(t *testing.T) {
	two := 2
	zero := 0
	accounts := []Account{
		{ID: "serves", Extension: claudeExt, Models: []ModelEntry{{Name: "m"}}, Weight: &two, Kind: protocol.CredentialOAuth},
		{ID: "excluded", Extension: claudeExt, ExcludedModels: []string{"m*"}},
		{ID: "renamed", Extension: claudeExt, ModelAlias: []ModelAlias{{Name: "m", Alias: "fast"}}},
		{ID: "prefixed", Extension: claudeExt, Prefix: "team"},
		{ID: "elsewhere", Extension: claudeExt, Models: []ModelEntry{{Name: "other"}}},
		{ID: "key", Extension: claudeExt, Models: []ModelEntry{{Name: "m"}}, Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "sk"}},
		{ID: "weightless", Extension: claudeExt, Kind: protocol.CredentialOAuth, Models: []ModelEntry{{Name: "m"}}, Weight: &zero},
		{ID: "off", Extension: claudeExt, Kind: protocol.CredentialOAuth, Models: []ModelEntry{{Name: "m"}}, Held: HealthDisabled},
		{ID: "busy", Extension: claudeExt, Kind: protocol.CredentialOAuth, Models: []ModelEntry{{Name: "m"}}, MaxConcurrency: 1},
		{ID: "cooling", Extension: claudeExt, Kind: protocol.CredentialOAuth, Models: []ModelEntry{{Name: "m"}}},
	}
	h := newHarness(t, Config{Strategy: StrategyWeighted, ForceModelPrefix: true}, accounts...)
	held := h.r.Generate(context.Background(), Request{LLM: llm.Request{Model: "m"}, Pin: "busy"})
	held.Next()
	defer held.Close()
	h.r.state.failure(h.account("cooling"), "m", 0, &llm.Error{Code: llm.CodeRateLimit, Scope: llm.ScopeModel, RetryAfterMS: time.Hour.Milliseconds()}, h.now, 0)

	p := h.r.Plan(context.Background(), PlanRequest{Model: "m"})
	if got := planIDs(p); !slices.Equal(got, []string{"serves"}) {
		t.Fatalf("order = %v, want only serves", got)
	}
	for id, want := range map[string]struct{ reason, rule string }{
		"excluded":   {MissExcluded, "m*"},
		"renamed":    {MissAlias, "fast"},
		"prefixed":   {MissPrefix, "team"},
		"elsewhere":  {MissNotOffered, ""},
		"key":        {DropOtherPool, claudeExt + " " + protocol.CredentialOAuth},
		"weightless": {LeftWeightZero, ""},
		"off":        {HealthDisabled, ""},
		"busy":       {LeftBusy, ""},
		"cooling":    {HealthCooling, ""},
	} {
		l, ok := leftOutBy(p, id)
		switch {
		case !ok:
			t.Errorf("%s is not left out: %+v", id, p.LeftOut)
		case l.Reason != want.reason || l.Rule != want.rule || l.Why == "":
			t.Errorf("%s left out as %q (rule %q, why %q), want %q (rule %q) and a why", id, l.Reason, l.Rule, l.Why, want.reason, want.rule)
		}
	}
	if l, _ := leftOutBy(p, "cooling"); l.Until == nil || !l.Until.Equal(h.now.Add(time.Hour)) || l.Why != "model m: rate limited" {
		t.Errorf("cooling = %+v, want until in an hour and the model named", l)
	}
	if len(p.LeftOut) != len(accounts)-1 {
		t.Errorf("left out %d accounts, want %d: %+v", len(p.LeftOut), len(accounts)-1, p.LeftOut)
	}
}

func TestPlanSaysHowTheNameMaps(t *testing.T) {
	h := newHarness(t, Config{Strategy: StrategyFillFirst},
		Account{ID: "alias", Priority: 3, ModelAlias: []ModelAlias{{Name: "real-model", Alias: "m"}}},
		Account{ID: "prefix", Priority: 2, Prefix: "team"},
		Account{ID: "listed", Priority: 1, Models: []ModelEntry{{Name: "upstream-m", Alias: "m"}}})
	p := h.r.Plan(context.Background(), PlanRequest{Model: "m"})
	want := map[string]Via{"alias": {Alias: "real-model", Unlisted: true}, "prefix": {Unlisted: true}, "listed": {Alias: "upstream-m"}}
	for _, s := range p.Order {
		got := Via{}
		if s.Via != nil {
			got = *s.Via
		}
		if got != want[s.ID] {
			t.Errorf("%s via %+v, want %+v", s.ID, got, want[s.ID])
		}
	}
	p = h.r.Plan(context.Background(), PlanRequest{Model: "team/m"})
	i := slices.IndexFunc(p.Order, func(s PlanStep) bool { return s.ID == "prefix" })
	if i < 0 || p.Order[i].Via == nil || p.Order[i].Via.Prefix != "team" || p.Order[i].Model != "m" {
		t.Errorf("team/m = %+v, want prefix's m through its prefix", p.Order)
	}
}

func TestPlanNamesThePausedProviderAndTheQuotaLeft(t *testing.T) {
	routed := []Account{{ID: "a", Extension: "pluxy/x", Settings: []byte(`{"base_url":"https://up.example"}`)},
		{ID: "b", Extension: "pluxy/x"}}
	h := newHarness(t, noBlocks(Config{PauseProviderAfter: pausedAfter(2)}), routed...)
	for seq := range uint64(2) {
		h.r.state.upstreamOutcome(h.account("a"), seq+1, &llm.Error{Code: llm.CodeUpstream, Status: 500, Scope: llm.ScopeEndpoint, Message: "upstream returned 500"}, h.now, 2, false)
	}
	used := 70.0
	reset := h.now.Add(3 * time.Hour)
	h.r.state.NoteQuota("b", &protocol.Quota{Limits: []protocol.QuotaLimit{{ID: "five_hour", Label: "5-hour", UsedPercent: &used, ResetsAt: reset.Unix()}}}, h.now, h.now)

	p := h.r.Plan(context.Background(), PlanRequest{Model: "m"})
	if l, ok := leftOutBy(p, "a"); !ok || l.Reason != LeftPaused || l.Until == nil || l.Why == "" {
		t.Errorf("a = %+v, want paused with an until and a why", l)
	}
	if len(p.Order) != 1 || p.Order[0].Quota == nil || p.Order[0].Quota.LeftPercent != 30 || p.Order[0].Quota.Label != "5-hour" ||
		!p.Order[0].Quota.ResetsAt.Equal(reset) {
		t.Errorf("order = %+v, want b with 30%% of its 5-hour window left", p.Order)
	}
}

func TestPlanLimitsAndPin(t *testing.T) {
	h := newHarness(t, Config{MaxAccounts: 3, MaxAttempts: 2}, accts("a", "b", "c")...)
	p := h.r.Plan(context.Background(), PlanRequest{Model: "m", Pin: "b"})
	if p.TriesAtMost != 2 || !slices.Equal(planIDs(p), []string{"b"}) {
		t.Errorf("plan = %+v, want b alone and at most 2 tries", p)
	}
	for _, id := range []string{"a", "c"} {
		if l, ok := leftOutBy(p, id); !ok || l.Reason != LeftNotPinned || l.Rule != "b" {
			t.Errorf("%s = %+v, want left out for the pin", id, l)
		}
	}
}

func TestPlanSaysWhatHoldsAnAccountWhoseBanIsDue(t *testing.T) {
	h, _ := bannedHarness(t, nil)
	h.now = h.now.Add(banCheckFirst)
	cooling := &scopeState{}
	cooling.blocks[kindIndex(blockRateLimit)] = block{until: h.now.Add(30 * time.Minute)}
	h.r.state.mu.Lock()
	h.r.state.scopes[scopeKey{kind: scopeModel, id: "a", model: "m"}] = cooling
	h.r.state.mu.Unlock()
	p := h.r.Plan(context.Background(), PlanRequest{Model: "m"})
	if l, ok := leftOutBy(p, "a"); !ok || l.Reason != HealthCooling || l.Until == nil || !l.Until.Equal(h.now.Add(30*time.Minute)) {
		t.Errorf("a = %+v, want cooling for 30 minutes: a request tries it once the cooldown ends", l)
	}
}

func TestPlanTakesReasonUntilAndWhyFromOneBlock(t *testing.T) {
	h := newHarness(t, Config{}, accts("a", "b")...)
	a := h.account("a")
	h.r.state.failure(a, "m", 0, &llm.Error{Code: llm.CodeQuota, Status: 429, Scope: llm.ScopeCredential, RetryAfterMS: time.Hour.Milliseconds(), QuotaWindowMinutes: 300}, h.now, 0)
	h.r.state.failure(a, "m", 0, &llm.Error{Code: llm.CodeRateLimit, Scope: llm.ScopeModel, RetryAfterMS: (2 * time.Hour).Milliseconds()}, h.now, 0)
	p := h.r.Plan(context.Background(), PlanRequest{Model: "m"})
	l, _ := leftOutBy(p, "a")
	if l.Reason != HealthCooling || l.State != HealthCooling || l.Until == nil || !l.Until.Equal(h.now.Add(2*time.Hour)) || l.Why != "model m: rate limited" {
		t.Errorf("a = %+v, want the two-hour rate limit throughout", l)
	}
	h = newHarness(t, Config{}, accts("a", "b")...)
	h.r.state.failure(h.account("a"), "m", 0, &llm.Error{Code: llm.CodeQuota, Status: 429, Scope: llm.ScopeCredential, RetryAfterMS: time.Hour.Milliseconds(), QuotaWindowMinutes: 300}, h.now, 0)
	if l, _ := leftOutBy(h.r.Plan(context.Background(), PlanRequest{Model: "m"}), "a"); l.Reason != HealthExhausted || l.State != HealthExhausted {
		t.Errorf("a = %+v, want exhausted", l)
	}
}

func TestPlanWeightZeroIsNotPooled(t *testing.T) {
	five, zero := 5, 0
	h := newHarness(t, Config{Strategy: StrategyWeighted},
		Account{ID: "A", Extension: claudeExt, Models: []ModelEntry{{Name: "m"}}, Weight: &five, Kind: protocol.CredentialOAuth},
		Account{ID: "B", Extension: "pluxy/codex", Models: []ModelEntry{{Name: "m"}}, Weight: &zero, Kind: protocol.CredentialOAuth},
		Account{ID: "C", Extension: "pluxy/codex", Models: []ModelEntry{{Name: "m"}}, Weight: &zero, Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "sk"}},
		Account{ID: "D", Extension: claudeExt, Models: []ModelEntry{{Name: "other"}}, Weight: &zero})
	p := h.r.Plan(context.Background(), PlanRequest{Model: "m"})
	for id, want := range map[string]string{"B": LeftWeightZero, "C": LeftWeightZero, "D": MissNotOffered} {
		if l, ok := leftOutBy(p, id); !ok || l.Reason != want {
			t.Errorf("%s = %+v, want %s", id, l, want)
		}
	}
}

func TestPlanKeepsTheStrongestReason(t *testing.T) {
	h := newHarness(t, Config{Chains: map[string][]Step{"big": {{Model: "m2", Accounts: []string{"c"}}}}},
		Account{ID: "b", Models: []ModelEntry{{Name: "m1"}}}, Account{ID: "c", Models: []ModelEntry{{Name: "m2"}}})
	if l, _ := leftOutBy(h.r.Plan(context.Background(), PlanRequest{Model: "big"}), "b"); l.Reason != DropNotInStep {
		t.Errorf("b = %+v, want not_in_step", l)
	}
	h = newHarness(t, Config{}, oauth("a"), apiKey("k", 0), Account{ID: "x", Extension: claudeExt, Models: []ModelEntry{{Name: "other"}}})
	p := h.r.Plan(context.Background(), PlanRequest{Model: "m", Pin: "a"})
	for _, id := range []string{"k", "x"} {
		if l, _ := leftOutBy(p, id); l.Reason != LeftNotPinned {
			t.Errorf("%s = %+v, want not_pinned", id, l)
		}
	}
}

func TestPlanStopsOnlyAtMaxAttempts(t *testing.T) {
	h := newHarness(t, Config{MaxAccounts: 1, RequestRetry: rounds(3)}, accts("a", "b", "c")...)
	if p := h.r.Plan(context.Background(), PlanRequest{Model: "m"}); p.TriesAtMost != 0 || len(p.Order) != 3 {
		t.Errorf("plan = %+v, want three accounts and no stop", p)
	}
}

func TestPlanMarksAnAccountABlockLetsTryOnce(t *testing.T) {
	h := newHarness(t, Config{}, accts("a", "b")...)
	a := h.account("a")
	h.r.state.failure(a, "m", 0, &llm.Error{Code: llm.CodeQuota, Status: 429, Scope: llm.ScopeCredential, RetryAfterMS: time.Hour.Milliseconds(), QuotaWindowMinutes: 300}, h.now, 0)
	for _, st := range h.r.state.scopes {
		for i := range st.blocks {
			if st.blocks[i].until.After(h.now) {
				st.blocks[i].pass = true
			}
		}
	}
	p := h.r.Plan(context.Background(), PlanRequest{Model: "m"})
	i := slices.IndexFunc(p.Order, func(s PlanStep) bool { return s.ID == "a" })
	if i < 0 || !p.Order[i].Check {
		t.Errorf("order = %+v, want a on trial", p.Order)
	}
}
