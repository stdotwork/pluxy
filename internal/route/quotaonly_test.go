package route

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

func quotaOnlyAccount(id string, models ...string) Account {
	a := Account{ID: id, QuotaOnly: true}
	for _, m := range models {
		a.Models = append(a.Models, ModelEntry{Name: m})
	}
	return a
}

func TestAQuotaOnlyAccountTakesNoRequests(t *testing.T) {
	for _, strategy := range Strategies {
		t.Run(strategy, func(t *testing.T) {
			h := newHarness(t, Config{Strategy: strategy}, quotaOnlyAccount("q"), Account{ID: "b"}, quotaOnlyAccount("r"))
			for range 4 {
				h.runOK("m")
			}
			h.wantAttempts("b", "b", "b", "b")
		})
	}
}

func TestAQuotaOnlyAccountIsNotABackup(t *testing.T) {
	q := quotaOnlyAccount("q")
	q.Priority = 10
	h := newHarness(t, Config{}, q, Account{ID: "b"})
	h.on("b", fail(llm.Error{Code: llm.CodeUpstream, Status: 502, Retryable: true, Scope: llm.ScopeEndpoint, Message: "down"}))
	e := lastError(t, h.run(h.req("m")))
	h.wantAttempts("b")
	if e.Code != llm.CodeUpstream {
		t.Errorf("error = %+v, want the routable account's own", e)
	}
}

func TestAModelOnlyAQuotaOnlyAccountListsIsUnknown(t *testing.T) {
	h := newHarness(t, Config{}, quotaOnlyAccount("q", "only-q"), Account{ID: "b", Models: []ModelEntry{{Name: "shared"}}}, quotaOnlyAccount("r", "shared"))
	e := lastError(t, h.run(h.req("only-q")))
	h.wantAttempts()
	want := `no account serves model "only-q". pluxy serves: shared.`
	if e.Code != llm.CodeNotFound || e.ProviderCode != "model_not_found" || !strings.HasPrefix(e.Message, want) {
		t.Errorf("error = %q %q %q, want not_found, model_not_found and %q", e.Code, e.ProviderCode, e.Message, want)
	}
	if e.Explain == nil || len(e.Explain.LeftOut) != 0 {
		t.Errorf("explain = %+v, want nothing left out", e.Explain)
	}
	h.runOK("shared")
	h.wantAttempts("b")
}

func TestServedModelsLeaveOutWhatOnlyQuotaOnlyAccountsServe(t *testing.T) {
	h := newHarness(t, Config{}, quotaOnlyAccount("q", "only-q", "shared"), Account{ID: "b", Models: []ModelEntry{{Name: "shared"}}})
	got := h.r.ServedModels(context.Background())
	if len(got) != 1 || got[0].ID != "shared" || !slices.Equal(got[0].Accounts, []string{"b"}) {
		t.Errorf("served = %+v, want only shared, from b", got)
	}
	if names := h.r.ModelNames(context.Background(), Everyone, ""); len(names) != 1 || names[0].Public != "shared" {
		t.Errorf("model names = %+v, want shared alone", names)
	}
}

func TestAPinnedQuotaOnlyAccountSaysSo(t *testing.T) {
	h := newHarness(t, Config{}, quotaOnlyAccount("q"), Account{ID: "b"})
	req := h.req("m")
	req.Pin = "q"
	e := lastError(t, h.run(req))
	if e.PinnedAccount != h.public("q") {
		t.Errorf("missing pin in history: %q", e.PinnedAccount)
	}
	h.wantAttempts()
	if e.Code != llm.CodeNotFound || e.ProviderCode != "account_quota_only" || e.Message != `account "`+h.public("q")+`" only shows its quota: pluxy sends it no requests` {
		t.Errorf("error = %q %q %q", e.Code, e.ProviderCode, e.Message)
	}
	req.Pin = h.public("q")
	if e := lastError(t, h.run(req)); e.ProviderCode != "account_quota_only" {
		t.Errorf("pinned by public ID: %+v", e)
	}
}

func TestSessionAffinityLeavesAnAccountThatBecameQuotaOnly(t *testing.T) {
	h := newHarness(t, Config{Strategy: StrategyFillFirst}, Account{ID: "a"}, Account{ID: "b"})
	req := Request{LLM: llm.Request{Model: "m"}, Tenant: "t", Session: "s"}
	h.run(req)
	if err := h.r.SetAccounts([]Account{quotaOnlyAccount("a"), {ID: "b"}}, nil); err != nil {
		t.Fatal(err)
	}
	h.run(req)
	h.wantAttempts("a", "b")
}

func TestAChainStepNamingAQuotaOnlyAccountSkipsIt(t *testing.T) {
	cfg := Config{Chains: map[string][]Step{"best": {{Model: "m", Accounts: []string{"q"}}, {Model: "m", Accounts: []string{"b"}}}}}
	h := newHarness(t, cfg, quotaOnlyAccount("q"), Account{ID: "b"})
	h.runOK("best")
	h.wantAttempts("b")

	p := h.r.Plan(context.Background(), PlanRequest{Model: "best"})
	if len(p.Order) != 1 || p.Order[0].ID != "b" {
		t.Errorf("plan order = %+v, want b alone", p.Order)
	}
	if len(p.LeftOut) != 1 || p.LeftOut[0].ID != "q" || p.LeftOut[0].State != LeftQuotaOnly || p.LeftOut[0].Step != 1 {
		t.Errorf("plan left out = %+v, want q in step 1 as quota_only", p.LeftOut)
	}

	h.on("b", fail(llm.Error{Code: llm.CodeUpstream, Status: 502, Retryable: true, Scope: llm.ScopeEndpoint, Message: "down"}))
	e := lastError(t, h.run(h.req("best")))
	i := slices.IndexFunc(e.Routed.LeftOut, func(l llm.LeftOut) bool { return l.ID == "q" })
	if i < 0 || e.Routed.LeftOut[i].State != LeftQuotaOnly || e.Routed.LeftOut[i].Model != "m" {
		t.Errorf("left out = %+v, want q as quota_only", e.Routed.LeftOut)
	}
	err := h.r.CheckSteps(context.Background(), cfg.Chains["best"])
	if err == nil || !strings.Contains(err.Error(), `account "q" only shows its quota`) {
		t.Errorf("CheckSteps = %v", err)
	}
}

func TestAChainStepKindLeavesOutQuotaOnlyAccountsOfOtherKinds(t *testing.T) {
	sub := quotaOnlyAccount("qsub", "m")
	sub.Kind = protocol.CredentialOAuth
	key := Account{ID: "key", Models: []ModelEntry{{Name: "m"}}, Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "sk"}}
	for _, c := range []struct {
		kind string
		left []string
	}{
		{protocol.CredentialAPIKey, nil},
		{protocol.CredentialOAuth, []string{"qsub"}},
	} {
		h := newHarness(t, Config{Chains: map[string][]Step{"best": {{Model: "m", Kind: c.kind}}}}, sub, key)
		var left []string
		for _, l := range h.r.Plan(context.Background(), PlanRequest{Model: "best"}).LeftOut {
			if l.State == LeftQuotaOnly {
				left = append(left, l.ID)
			}
		}
		if !slices.Equal(left, c.left) {
			t.Errorf("step kind %s: quota_only left out = %v, want %v", c.kind, left, c.left)
		}
	}
}

func TestPlanShowsQuotaOnlyAccountsLeftOut(t *testing.T) {
	h := newHarness(t, Config{}, Account{ID: "a"}, quotaOnlyAccount("q"), quotaOnlyAccount("other", "other-model"))
	p := h.r.Plan(context.Background(), PlanRequest{Model: "m"})
	if len(p.Order) != 1 || p.Order[0].ID != "a" {
		t.Errorf("order = %+v", p.Order)
	}
	if len(p.LeftOut) != 1 || p.LeftOut[0].ID != "q" || p.LeftOut[0].State != LeftQuotaOnly {
		t.Errorf("left out = %+v, want q as quota_only", p.LeftOut)
	}
}

func TestAStrategyNeverSeesAQuotaOnlyAccount(t *testing.T) {
	h := newHarness(t, Config{Strategy: "acme/pace/weekly"}, Account{ID: "a"}, quotaOnlyAccount("q"), Account{ID: "c"})
	s := &fakeStrategy{name: "acme/pace/weekly", answer: last()}
	h.r.UseRouters(&Routers{Strategy: s})
	h.runOK("m")
	if len(s.calls) != 1 {
		t.Fatalf("strategy calls = %d, want 1", len(s.calls))
	}
	for _, c := range s.calls[0].Candidates {
		if c.ID == h.public("q") {
			t.Errorf("candidates = %+v hold the quota-only account", s.calls[0].Candidates)
		}
	}
}

func TestAVirtualModelTargetOnAQuotaOnlyAccountIsLeftOut(t *testing.T) {
	h := newHarness(t, Config{}, quotaOnlyAccount("q", "m"), Account{ID: "b", Models: []ModelEntry{{Name: "n"}}})
	v := &fakeVirtual{answer: func(protocol.RouteModelRequest) ([]string, json.RawMessage, error) {
		return []string{"m", "n"}, nil, nil
	}}
	h.r.UseRouters(&Routers{Models: map[string]VirtualModel{"auto": v}})
	h.runOK("auto")
	h.wantAttempts("b")
}

func TestRefreshSkipsQuotaOnlyAccounts(t *testing.T) {
	h, rd := soonestHarness(t, nil, Config{}, quotaOnlyAccount("q"), Account{ID: "b"})
	if !slices.Equal(rd.calls, []string{"b"}) {
		t.Errorf("readings = %v, want b alone", rd.calls)
	}
	h.r.Check(context.Background())
	if slices.Contains(rd.calls, "q") {
		t.Errorf("readings = %v hold the quota-only account", rd.calls)
	}
	var ids []string
	for _, a := range h.r.Accounts() {
		ids = append(ids, a.ID)
	}
	if !slices.Equal(ids, []string{"b"}) {
		t.Errorf("accounts in service = %v, want b alone", ids)
	}
}

func TestANamedQuotaOnlyAccountsModelsAreRefreshedButNotWithEveryAccount(t *testing.T) {
	h := newHarness(t, Config{}, quotaOnlyAccount("q"), Account{ID: "b"}, Account{ID: "off", Held: HealthDisabled})
	h.r.UseCatalog(func(_ context.Context, a Account, _ *protocol.Credential) (*protocol.ModelList, *llm.Error) {
		return &protocol.ModelList{Models: []protocol.Model{{ID: "m-" + a.ID}}}, nil
	})
	if res := h.r.RefreshModels(context.Background(), "q"); len(res) != 1 || res[0].Account != "q" || res[0].Models != 1 || res[0].Error != "" {
		t.Errorf("refreshing q = %+v, want q's one model", res)
	}
	if res := h.r.RefreshModels(context.Background(), "off"); len(res) != 0 {
		t.Errorf("refreshing the turned-off account = %+v, want nothing, as before quota-only accounts", res)
	}
	var ids []string
	for _, r := range h.r.RefreshModels(context.Background(), "") {
		ids = append(ids, r.Account)
	}
	if !slices.Equal(ids, []string{"b"}) {
		t.Errorf("refreshing every account read %v, want b alone", ids)
	}
}
