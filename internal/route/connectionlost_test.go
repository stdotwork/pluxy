package route

import (
	"testing"

	"github.com/stdotwork/pluxy/internal/usage"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

func TestARequestThatMayHaveRunGoesToNoOtherModelOfItsPool(t *testing.T) {
	lost := fail(llm.Error{Code: llm.CodeUnavailable, Scope: llm.ScopeEndpoint, ProviderCode: llm.ProviderConnectionLost})
	pool := Account{ID: "a", Models: []ModelEntry{{Name: "m-1", Alias: "m"}, {Name: "m-2", Alias: "m"}}}
	h := newHarness(t, Config{}, pool)
	h.on("a", lost, ok())
	if evs := h.run(h.req("m")); evs[0].Error == nil || evs[0].Error.ProviderCode != llm.ProviderConnectionLost {
		t.Errorf("got %+v, want the lost connection", evs[0])
	}
	h.wantAttempts("a")

	h = newHarness(t, Config{}, pool)
	h.on("a", lost, ok())
	req := h.req("m")
	req.ReadOnly = true
	h.run(req)
	h.wantAttempts("a", "a")
}

func TestALostConnectionToAServerWithoutAKeyMovesOn(t *testing.T) {
	lost := fail(llm.Error{Code: llm.CodeUnavailable, Scope: llm.ScopeEndpoint, ProviderCode: llm.ProviderConnectionLost, Message: llm.ConnectionLostWhy + "reset"})
	timedOut := fail(llm.Error{Code: llm.CodeExtensionTimeout, Status: 504, Retryable: true, Scope: llm.ScopeEndpoint, Message: "nothing came"})
	const plain = "the connection to the server was lost before it answered: reset"
	local, key := Account{ID: "a", Kind: "none"}, Account{ID: "b", Kind: protocol.CredentialAPIKey}
	pool := Account{ID: "a", Kind: "none", Models: []ModelEntry{{Name: "m-1", Alias: "m"}, {Name: "m-2", Alias: "m"}}}
	for _, tc := range []struct {
		name     string
		accounts []Account
		replies  map[string][]script
		price    float64
		once     bool
		want     []string
		provider string
		message  string
	}{
		{name: "to a key", accounts: []Account{local, key}, replies: map[string][]script{"a": {lost}}, want: []string{"a", "b"}},
		{name: "to another server without a key", accounts: []Account{local, {ID: "b", Kind: "none"}}, replies: map[string][]script{"a": {lost}}, want: []string{"a", "b"}},
		{name: "to the next pool member", accounts: []Account{pool}, replies: map[string][]script{"a": {lost, ok()}}, want: []string{"a", "a"}},
		{name: "nowhere else", accounts: []Account{local}, replies: map[string][]script{"a": {lost}}, want: []string{"a"}, message: plain},
		{name: "a request to send once", accounts: []Account{local, key}, replies: map[string][]script{"a": {lost}}, once: true, want: []string{"a"}, message: plain},
		{name: "with a price", accounts: []Account{local, key}, replies: map[string][]script{"a": {lost}}, price: 1, want: []string{"a"},
			provider: llm.ProviderConnectionLost, message: llm.ConnectionLostWhy + "reset"},
		{name: "after a paid timeout", accounts: []Account{{ID: "b", Kind: protocol.CredentialAPIKey}, local}, replies: map[string][]script{"b": {timedOut}, "a": {lost}}, want: []string{"b", "a"},
			provider: ProviderPaidTimeout, message: paidTimeoutWhy + "nothing came"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var chain []Step
			for _, a := range tc.accounts {
				chain = append(chain, Step{Model: "m", Accounts: []string{a.ID}})
			}
			h := newHarness(t, Config{Strategy: StrategyFillFirst, Chains: map[string][]Step{"asked": chain}}, tc.accounts...)
			h.r.UsePrices(map[string]usage.Rates{"m": {Input: tc.price}})
			for id, replies := range tc.replies {
				h.on(id, replies...)
			}
			req := h.req("asked")
			req.Once = tc.once
			ev := lastEvent(h.run(req))
			h.wantAttempts(tc.want...)
			if tc.message == "" {
				if ev.Type != llm.EventFinish {
					t.Errorf("got %+v, want an answer", ev.Error)
				}
				return
			}
			if e := ev.Error; e == nil || e.ProviderCode != tc.provider || e.Message != tc.message {
				t.Errorf("got %+v, want provider code %q and message %q", e, tc.provider, tc.message)
			}
		})
	}
}
