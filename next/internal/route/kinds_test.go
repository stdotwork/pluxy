package route

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

func subscription(id string, priority int) Account {
	return Account{ID: id, Extension: claudeExt, Models: []ModelEntry{{Name: "m"}}, Priority: priority, Managed: true, Kind: protocol.CredentialOAuth}
}

func apiKey(id string, priority int) Account {
	return Account{ID: id, Extension: claudeExt, Models: []ModelEntry{{Name: "m"}}, Priority: priority,
		Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "sk-" + id}}
}

func TestSubscriptionOutOfQuotaDoesNotMoveToAnAPIKey(t *testing.T) {
	h := newChainHarness(t, Config{}, apiKey("key", 0), subscription("sub", 0))
	h.r.UseCredentials(&fakeCredentials{version: 1})
	h.on("sub", usageLimited(2*time.Hour))
	reset := h.now.Add(2 * time.Hour)
	for i := range 2 {
		evs := h.run(h.req("m", ""))
		e := evs[len(evs)-1].Error
		if e == nil || e.UsageLimit == nil || !e.QuotaResetsAt.Equal(reset) {
			t.Fatalf("request %d: %+v, want the all-accounts-out reply with the subscription's reset", i, evs[len(evs)-1])
		}
	}
	h.wantAttempts("sub")
}

func TestAPIKeyOutOfQuotaDoesNotMoveToASubscription(t *testing.T) {
	h := newChainHarness(t, Config{}, subscription("sub", 0), apiKey("key", 1))
	h.r.UseCredentials(&fakeCredentials{version: 1})
	h.on("key", usageLimited(time.Hour))
	evs := h.run(h.req("m", ""))
	if e := evs[len(evs)-1].Error; e == nil || e.Code != llm.CodeQuota {
		t.Fatalf("got %+v, want the quota reply: the API key comes first and nothing moves to the subscription", evs[len(evs)-1])
	}
	h.wantAttempts("key")
}

func TestSubscriptionsServeFirstOnATie(t *testing.T) {
	h := newChainHarness(t, Config{}, apiKey("key", 0), subscription("sub1", 0), subscription("sub2", 0))
	h.r.UseCredentials(&fakeCredentials{version: 1})
	for range 4 {
		h.served("m", "")
	}
	if slices.Contains(h.attempts, "key") {
		t.Errorf("attempts = %v, want the subscriptions only", h.attempts)
	}
	for _, sm := range h.r.ServedModels(context.Background()) {
		if sm.ID == "m" && !slices.Equal(sm.Accounts, []string{"sub1", "sub2"}) {
			t.Errorf("model list has m on %v, want the subscriptions that serve it", sm.Accounts)
		}
	}
}

func TestAPIKeyFirstInTheOrderServesAlone(t *testing.T) {
	h := newChainHarness(t, Config{}, subscription("sub", 0), apiKey("key1", 2), apiKey("key2", 1))
	h.r.UseCredentials(&fakeCredentials{version: 1})
	h.on("key1", usageLimited(time.Hour))
	if a := h.served("m", ""); a.Account != "key2" || a.Why != WhyBackup {
		t.Errorf("served by %+v, want key2 as the API keys' backup", a)
	}
	h.wantAttempts("key1", "key2")
}

func TestChainMovesFromSubscriptionsToAPIKeys(t *testing.T) {
	chains := map[string][]Step{"m": {{Model: "m"}, {Model: "m", Accounts: []string{"key"}}}}
	h := newChainHarness(t, Config{Chains: chains}, apiKey("key", 0), subscription("sub", 0))
	h.r.UseCredentials(&fakeCredentials{version: 1})
	if a := h.served("m", ""); a.Account != "sub" || a.Step != 1 {
		t.Errorf("first request served by %+v, want sub at step 1", a)
	}
	h.on("sub", usageLimited(time.Hour))
	if a := h.served("m", ""); a.Account != "key" || a.Step != 2 {
		t.Errorf("with the subscription out: served by %+v, want key at step 2", a)
	}
}

func TestStepNamingAProviderKeepsOneKind(t *testing.T) {
	chains := map[string][]Step{"alias": {{Model: "m", Provider: claudeExt}}}
	h := newChainHarness(t, Config{Chains: chains}, apiKey("key", 0), subscription("sub", 0))
	h.r.UseCredentials(&fakeCredentials{version: 1})
	h.on("sub", usageLimited(time.Hour))
	evs := h.run(h.req("alias", ""))
	if e := evs[len(evs)-1].Error; e == nil || e.Code != llm.CodeQuota {
		t.Fatalf("got %+v, want the quota reply: a step that names no accounts keeps one kind", evs[len(evs)-1])
	}
	h.wantAttempts("sub")
}

func TestRequestWithoutAModelKeepsOneKindPerProvider(t *testing.T) {
	other := Account{ID: "other", Extension: codexExt, Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "sk-other"}}
	h := newChainHarness(t, Config{Strategy: StrategyFillFirst}, apiKey("key", 0), subscription("sub", 0), other)
	h.r.UseCredentials(&fakeCredentials{version: 1})
	h.on("sub", usageLimited(time.Hour))
	req := h.req("", "")
	req.AnyModel = true
	evs := h.run(req)
	if last := evs[len(evs)-1]; last.Type != llm.EventFinish {
		t.Fatalf("got %+v, want other to serve", last)
	}
	h.wantAttempts("sub", "other")
}

func TestAccountWithoutACredentialKindComesLastOnATie(t *testing.T) {
	bare := Account{ID: "bare", Extension: claudeExt, Models: []ModelEntry{{Name: "m"}}}
	h := newChainHarness(t, Config{}, bare, apiKey("key", 0))
	if a := h.served("m", ""); a.Account != "key" {
		t.Errorf("served by %+v, want the API key: an account with no credential kind does not take the tie", a)
	}
}

func leftOutWith(x *llm.Explain, account string) (llm.LeftOut, bool) {
	i := slices.IndexFunc(x.LeftOut, func(l llm.LeftOut) bool { return l.Account == account })
	if i < 0 {
		return llm.LeftOut{}, false
	}
	return x.LeftOut[i], true
}

func TestFailedRequestNamesTheOtherKindOfAccessItSetAside(t *testing.T) {
	h := newChainHarness(t, Config{}, apiKey("key", 0), subscription("sub", 0))
	h.r.UseCredentials(&fakeCredentials{version: 1})
	h.on("sub", rateLimited(time.Hour))
	evs := h.run(h.req("m", ""))
	e := evs[len(evs)-1].Error
	if e == nil || e.Explain == nil || e.Routed == nil {
		t.Fatalf("got %+v, want an error with an explanation", evs[len(evs)-1])
	}
	h.wantAttempts("sub")
	key := h.r.state.PublicID("key")
	l, ok := leftOutWith(e.Explain, key)
	if !ok || l.State != DropOtherPool || l.Provider != "" || l.Model != "" || l.ID != "" || l.Until != nil {
		t.Errorf("left out = %+v, want the API key as other_pool with no provider, model or config ID", e.Explain.LeftOut)
	}
	if len(e.Explain.LeftOut) != 1 || len(e.Explain.Tried) != 1 {
		t.Errorf("explanation = %+v, want the subscription tried and the key left out", e.Explain)
	}
	if l, ok := leftOutWith(e.Routed, key); !ok || l.ID != "key" || l.State != DropOtherPool {
		t.Errorf("the log's left_out = %+v, want key with its config ID", e.Routed.LeftOut)
	}
	p := h.r.Plan(context.Background(), PlanRequest{Model: "m"})
	if got, ok := leftOutBy(p, "key"); !ok || got.Reason != DropOtherPool {
		t.Errorf("plan left out = %+v, want key as other_pool, the word the error uses", p.LeftOut)
	}
}

func TestFailedChainRequestNamesTheOtherKindWithItsProviderAndModel(t *testing.T) {
	chains := map[string][]Step{"alias": {{Model: "m", Provider: claudeExt}}}
	h := newChainHarness(t, Config{Chains: chains}, apiKey("key", 0), subscription("sub", 0))
	h.r.UseCredentials(&fakeCredentials{version: 1})
	h.on("sub", rateLimited(time.Hour))
	evs := h.run(h.req("alias", ""))
	e := evs[len(evs)-1].Error
	if e == nil || e.Explain == nil {
		t.Fatalf("got %+v, want an error with an explanation", evs[len(evs)-1])
	}
	l, ok := leftOutWith(e.Explain, h.r.state.PublicID("key"))
	if !ok || l.State != DropOtherPool || l.Provider != claudeExt || l.Model != "m" {
		t.Errorf("left out = %+v, want the API key as other_pool, named by provider and model", e.Explain.LeftOut)
	}
}

func TestOtherKindAStepNamesIsTriedNotLeftOut(t *testing.T) {
	chains := map[string][]Step{"m": {{Model: "m"}, {Model: "m", Accounts: []string{"key"}}}}
	h := newChainHarness(t, Config{Chains: chains}, apiKey("key", 0), subscription("sub", 0))
	h.r.UseCredentials(&fakeCredentials{version: 1})
	h.on("sub", rateLimited(time.Hour))
	h.on("key", rateLimited(time.Hour))
	evs := h.run(h.req("m", ""))
	e := evs[len(evs)-1].Error
	if e == nil || e.Explain == nil {
		t.Fatalf("got %+v, want an error with an explanation", evs[len(evs)-1])
	}
	h.wantAttempts("sub", "key")
	if len(e.Explain.Tried) != 2 || len(e.Explain.LeftOut) != 0 {
		t.Errorf("explanation = %+v, want both accounts tried and none left out", e.Explain)
	}
}

func TestFailedRequestWithoutAModelNamesTheOtherKind(t *testing.T) {
	h := newChainHarness(t, Config{}, apiKey("key", 0), subscription("sub", 0))
	h.r.UseCredentials(&fakeCredentials{version: 1})
	h.on("sub", rateLimited(time.Hour))
	req := h.req("", "")
	req.AnyModel = true
	evs := h.run(req)
	e := evs[len(evs)-1].Error
	if e == nil || e.Explain == nil {
		t.Fatalf("got %+v, want an error with an explanation", evs[len(evs)-1])
	}
	if l, ok := leftOutWith(e.Explain, h.r.state.PublicID("key")); !ok || l.State != DropOtherPool {
		t.Errorf("left out = %+v, want the API key as other_pool", e.Explain.LeftOut)
	}
}

func TestFailedRequestDoesNotNameAnotherProvidersAccounts(t *testing.T) {
	other := Account{ID: "other", Extension: codexExt, Models: []ModelEntry{{Name: "m"}}, Priority: 0,
		Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "sk-other"}}
	h := newChainHarness(t, Config{}, subscription("sub", 1), apiKey("key", 0), other)
	h.r.UseCredentials(&fakeCredentials{version: 1})
	h.on("sub", rateLimited(time.Hour))
	evs := h.run(h.req("m", ""))
	e := evs[len(evs)-1].Error
	if e == nil || e.Explain == nil {
		t.Fatalf("got %+v, want an error with an explanation", evs[len(evs)-1])
	}
	h.wantAttempts("sub")
	if len(e.Explain.LeftOut) != 1 || e.Explain.LeftOut[0].Account != h.r.state.PublicID("key") {
		t.Errorf("left out = %+v, want only the API key of the same provider", e.Explain.LeftOut)
	}
}

func TestOtherKindIsListedOnceWhenSeveralStepsSetItAside(t *testing.T) {
	chains := map[string][]Step{"c": {{Model: "m"}, {Model: "m", Provider: claudeExt}}}
	h := newChainHarness(t, Config{Chains: chains}, apiKey("key", 0), subscription("sub", 0))
	h.r.UseCredentials(&fakeCredentials{version: 1})
	h.on("sub", rateLimited(time.Hour))
	evs := h.run(h.req("c", ""))
	e := evs[len(evs)-1].Error
	if e == nil || e.Explain == nil {
		t.Fatalf("got %+v, want an error with an explanation", evs[len(evs)-1])
	}
	key := h.r.state.PublicID("key")
	var n int
	for _, l := range e.Explain.LeftOut {
		if l.Account == key {
			n++
		}
	}
	if n != 1 {
		t.Errorf("left out = %+v, want the API key once", e.Explain.LeftOut)
	}
}
