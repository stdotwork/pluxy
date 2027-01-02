package route

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

var (
	codexKey  = Caller{Keys: []string{"k-codex"}, Tools: []string{"codex"}}
	claudeKey = Caller{Keys: []string{"k-claude"}, Tools: []string{"claude-code"}}
	noKey     = Caller{}
)

func friendKey(accounts ...string) Caller {
	return Caller{Keys: []string{"k-friend"}, Accounts: &accounts}
}

func (h *harness) as(w Caller, model string) []llm.Event {
	h.attempts = nil
	req := h.req(model)
	req.Caller = w
	return h.run(req)
}

func TestAnAccountIsUsedOnlyWhenItsRuleAndTheKeyBothAllowIt(t *testing.T) {
	work := Account{ID: "work", OnlyFor: []string{"codex"}}
	byKey := Account{ID: "work", OnlyFor: []string{"k-codex"}}
	notClaude := Account{ID: "work", NotFor: []string{"claude-code"}}
	for name, c := range map[string]struct {
		account Account
		caller  Caller
		want    bool
	}{
		"only for the tool":              {work, codexKey, true},
		"another tool":                   {work, claudeKey, false},
		"no key":                         {work, noKey, false},
		"only for the key":               {byKey, codexKey, true},
		"another key":                    {byKey, claudeKey, false},
		"kept out of the tool":           {notClaude, claudeKey, false},
		"not the tool kept out":          {notClaude, codexKey, true},
		"no key and one tool kept out":   {notClaude, noKey, true},
		"key limited to it":              {Account{ID: "work"}, friendKey("work"), true},
		"key limited to another":         {Account{ID: "work"}, friendKey("other"), false},
		"key limited to nothing":         {Account{ID: "work"}, friendKey(), false},
		"the key allows, the rule not":   {work, friendKey("work"), false},
		"everyone":                       {work, Everyone, true},
		"home's list, a lent account":    {Account{ID: "work-2", HomeID: "work", Lent: true}, Caller{HomeAccounts: &[]string{"work"}}, true},
		"home's list, one's own account": {Account{ID: "work"}, Caller{HomeAccounts: &[]string{"work"}}, false},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, Config{}, c.account)
			evs := h.as(c.caller, "m")
			if got := evs[len(evs)-1].Type == llm.EventFinish; got != c.want {
				t.Errorf("served = %v, want %v (%+v)", got, c.want, evs[len(evs)-1].Error)
			}
			if !c.want && len(h.attempts) != 0 {
				t.Errorf("tried %v", h.attempts)
			}
		})
	}
}

func TestAKeptAccountIsNotUsedWhenOnlyItHasRoom(t *testing.T) {
	h := newHarness(t, Config{}, Account{ID: "work", OnlyFor: []string{"codex"}}, Account{ID: "mine"})
	h.on("mine", fail(llm.Error{Code: llm.CodeQuota, Status: 429, Retryable: true, Scope: llm.ScopeCredential, Message: "used up", RetryAfterMS: (5 * time.Hour).Milliseconds()}))
	e := lastError(t, h.as(claudeKey, "m"))
	h.wantAttempts("mine")
	if e.Status != 429 || !strings.Contains(e.Message, "kept for other tools") {
		t.Errorf("error = %d %q, want the usage limit, saying accounts are kept", e.Status, e.Message)
	}
}

func TestKeepingASubscriptionForOneToolDoesNotMoveAnotherToAPaidKey(t *testing.T) {
	plan := Account{ID: "plan", Kind: protocol.CredentialOAuth, OnlyFor: []string{"codex"}}
	paid := Account{ID: "paid", Kind: protocol.CredentialAPIKey}
	h := newHarness(t, Config{}, plan, paid)
	e := lastError(t, h.as(claudeKey, "m"))
	h.wantAttempts()
	if !strings.Contains(e.Message, "kept for other tools") {
		t.Errorf("error = %q", e.Message)
	}
	h.as(friendKey("paid"), "m")
	h.wantAttempts("paid")
}

func TestAChainGoesOnPastAStepKeptForOthers(t *testing.T) {
	h := newHarness(t, Config{Chains: map[string][]Step{"m": {{Model: "m", Accounts: []string{"work"}}, {Model: "m", Accounts: []string{"mine"}}}}},
		Account{ID: "work", OnlyFor: []string{"codex"}}, Account{ID: "mine"})
	h.as(claudeKey, "m")
	h.wantAttempts("mine")
	h.as(codexKey, "m")
	h.wantAttempts("work")
}

func TestAConversationMovesOffAnAccountThatIsKeptForOthers(t *testing.T) {
	h := newHarness(t, Config{Strategy: StrategyFillFirst}, Account{ID: "work"}, Account{ID: "mine"})
	ask := func() {
		h.attempts = nil
		req := h.req("m")
		req.Caller, req.Session = claudeKey, "chat"
		h.run(req)
	}
	ask()
	h.wantAttempts("work")
	h.setAccounts(Account{ID: "work", NotFor: []string{"claude-code"}}, Account{ID: "mine"})
	ask()
	h.wantAttempts("mine")
}

func TestNamingAKeptAccountDoesNotOpenIt(t *testing.T) {
	h := newHarness(t, Config{}, Account{ID: "work", OnlyFor: []string{"codex"}}, Account{ID: "mine"})
	req := h.req("m")
	req.Caller, req.Pin = claudeKey, "work"
	e := lastError(t, h.run(req))
	h.wantAttempts()
	if e.PinnedAccount != h.public("work") || !strings.Contains(e.Message, "kept for other tools") || strings.Contains(e.Message, `"work"`) {
		t.Errorf("error = %q", e.Message)
	}
}

func TestALimitedKeySeesOnlyItsModelsAndNoOtherAccount(t *testing.T) {
	h := newHarness(t, Config{}, Account{ID: "secret-work", Models: []ModelEntry{{Name: "a"}}}, Account{ID: "shared", Models: []ModelEntry{{Name: "b"}}})
	var ids []string
	for _, m := range h.r.ServedModelsTo(context.Background(), friendKey("shared")) {
		ids = append(ids, m.ID)
	}
	if !slices.Equal(ids, []string{"b"}) {
		t.Errorf("models = %v, want b", ids)
	}
	e := lastError(t, h.as(friendKey("shared"), "a"))
	if !strings.Contains(e.Message, "this key may use") || strings.Contains(e.Message, "secret-work") || e.Explain != nil && len(e.Explain.LeftOut) > 0 {
		t.Errorf("error = %q (%+v)", e.Message, e.Explain)
	}
	req := h.req("a")
	req.Caller = friendKey("shared")
	for _, pin := range []string{"secret-work", h.public("secret-work"), "untrusted-pin", "acc_1234abcd"} {
		req.Pin = pin
		e := lastError(t, h.run(req))
		if e.ProviderCode != ProviderAccountNotFound || e.PinnedAccount != "" || strings.Contains(e.Message, pin) {
			t.Errorf("unknown pin %q: %+v", pin, e)
		}
	}
}

func TestThePlanFollowsTheKey(t *testing.T) {
	h := newHarness(t, Config{}, Account{ID: "work", OnlyFor: []string{"codex"}}, Account{ID: "mine"})
	order := func(w Caller) (ids []string, left []PlanLeftOut) {
		p := h.r.Plan(context.Background(), PlanRequest{Model: "m", Caller: w})
		for _, s := range p.Order {
			ids = append(ids, s.ID)
		}
		return ids, p.LeftOut
	}
	if ids, _ := order(codexKey); !slices.Contains(ids, "work") {
		t.Errorf("Codex's order = %v, want work in it", ids)
	}
	ids, left := order(claudeKey)
	if !slices.Equal(ids, []string{"mine"}) || len(left) != 1 || left[0].Reason != HeldForOthers || left[0].Why != "kept for codex (only_for)" {
		t.Errorf("Claude Code's order = %v, left out %+v", ids, left)
	}
}

func TestAnAccountTakesOneKindOfRule(t *testing.T) {
	a := Account{ID: "a", OnlyFor: []string{"codex"}, NotFor: []string{"pi"}}
	if err := a.Check(); err == nil {
		t.Error("only_for and not_for together were taken")
	}
}

func TestALimitedKeyIsNotToldOfOthersAccountsThatWaitForTheirProvider(t *testing.T) {
	h := newHarness(t, Config{}, Account{ID: "shared", Models: []ModelEntry{{Name: "b"}}})
	h.r.UseWaiting(func() []WaitingAccount {
		return []WaitingAccount{{ID: "me@example.test", HomeID: "me@example.test", Why: "queued", Fix: "wait"}, {ID: "mine-2", HomeID: "mine", Why: "queued", Fix: "wait"}}
	})
	home := []string{"mine"}
	for name, w := range map[string]Caller{"its own list": friendKey("shared"), "its home's list": {HomeAccounts: &home}} {
		e := lastError(t, h.as(w, "a"))
		if strings.Contains(e.Message, "me@example.test") || strings.Contains(e.Message, "mine-2") != (w.HomeAccounts != nil) {
			t.Errorf("%s: %q", name, e.Message)
		}
	}
	if e := lastError(t, h.as(noKey, "a")); !strings.Contains(e.Message, "me@example.test") {
		t.Errorf("a key without limits is not told what the model waits for: %q", e.Message)
	}
}
