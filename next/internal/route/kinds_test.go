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
