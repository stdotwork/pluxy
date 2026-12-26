package route

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/usage"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

func TestARequestThatTimedOutIsNeverPaidForTwice(t *testing.T) {
	const signIn, key, none = protocol.CredentialOAuth, protocol.CredentialAPIKey, "none"
	timedOut := fail(llm.Error{Code: llm.CodeExtensionTimeout, Status: 504, Retryable: true, Scope: llm.ScopeEndpoint, Message: "nothing came"})
	unsafe := fail(llm.Error{Code: llm.CodeExtensionTimeout, Status: 504, Scope: llm.ScopeEndpoint, Message: "nothing came"})
	overloaded := fail(llm.Error{Code: llm.CodeUnavailable, Status: 503, Retryable: true, Scope: llm.ScopeEndpoint, Message: "overloaded"})
	account := func(id, kind string) Account { return Account{ID: id, Kind: kind, ProxyURL: "http://proxy-" + id} }
	spends := func(id string) Account { a := account(id, signIn); a.SpendPaidUsage = true; return a }
	headed := account("b", none)
	headed.Headers = map[string]string{"Authorization": "Bearer fake"}
	pool := account("p", key)
	pool.Models = []ModelEntry{{Name: "m-1", Alias: "m"}, {Name: "m-2", Alias: "m"}}
	reading := func(used float64) func(h *harness) {
		return func(h *harness) {
			h.r.state.NoteQuota("b", &protocol.Quota{Limits: []protocol.QuotaLimit{
				{ID: "week", UsedPercent: &used, WindowSeconds: 604800, ResetsAt: h.now.Add(time.Hour).Unix()}}}, h.now, h.now)
		}
	}
	for _, tc := range []struct {
		name     string
		cfg      Config
		accounts []Account
		replies  map[string]script
		prices   map[string]usage.Rates
		prepare  func(*harness)
		request  func(*Request)
		want     []string
		answered bool
		unpaid   bool
	}{
		{name: "key to key", accounts: []Account{account("a", key), account("b", key)}, want: []string{"a"}},
		{name: "one key", accounts: []Account{account("a", key)}, want: []string{"a"}},
		{name: "one key that may wait and try again", cfg: noBlocks(Config{RequestRetry: new(3), MaxWaitMS: 60_000}), accounts: []Account{account("a", key)}, want: []string{"a"}},
		{name: "a kind that is no sign-in", accounts: []Account{account("a", "adc"), account("b", "adc")}, want: []string{"a"}},
		{name: "plan to plan", accounts: []Account{account("a", signIn), account("b", signIn)}, want: []string{"a", "b"}, answered: true},
		{name: "plan to key", accounts: []Account{account("a", signIn), account("b", key)}, want: []string{"a", "b"}, answered: true},
		{name: "key to plan", accounts: []Account{account("a", key), account("b", signIn)}, want: []string{"a", "b"}, answered: true},
		{name: "key past a key to plan", accounts: []Account{account("a", key), account("k", key), account("b", signIn)}, want: []string{"a", "b"}, answered: true},
		{name: "plan to key to key", accounts: []Account{account("a", signIn), account("b", key), account("c", key)},
			replies: map[string]script{"b": timedOut}, want: []string{"a", "b"}},
		{name: "key to a plan that refuses, to key", accounts: []Account{account("a", key), account("b", signIn), account("c", key)},
			replies: map[string]script{"b": overloaded}, want: []string{"a", "b"}},
		{name: "key to a sign-in that spends paid usage, with no reading", accounts: []Account{account("a", key), spends("b")}, want: []string{"a"}},
		{name: "key to a sign-in that spends paid usage, its plan used up", accounts: []Account{account("a", key), spends("b")}, prepare: reading(100), want: []string{"a"}},
		{name: "key to a sign-in that spends paid usage, with room in its plan", accounts: []Account{account("a", key), spends("b")}, prepare: reading(40), want: []string{"a", "b"}, answered: true},
		{name: "an overloaded key to key", accounts: []Account{account("a", key), account("b", key)},
			replies: map[string]script{"a": overloaded}, want: []string{"a", "b"}, answered: true},
		{name: "a pool on one key", accounts: []Account{pool}, want: []string{"p"}},
		{name: "a pool on one key, not safe to send again", accounts: []Account{pool}, replies: map[string]script{"p": unsafe}, want: []string{"p"}},
		{name: "key to a server without a key", accounts: []Account{account("a", key), account("b", none)}, want: []string{"a", "b"}, answered: true},
		{name: "a server without a key to key", accounts: []Account{account("a", none), account("b", key)}, want: []string{"a", "b"}, answered: true},
		{name: "a server without a key to key to key", accounts: []Account{account("a", none), account("b", key), account("c", key)},
			replies: map[string]script{"b": timedOut}, want: []string{"a", "b"}},
		{name: "a server without a key to another", accounts: []Account{account("a", none), account("b", none)}, want: []string{"a", "b"}, answered: true},
		{name: "one server without a key", accounts: []Account{account("a", none)}, want: []string{"a"}, unpaid: true},
		{name: "key to a server without a key that has a price", accounts: []Account{account("a", key), account("b", none)},
			prices: map[string]usage.Rates{"M": {Input: 1}}, want: []string{"a"}},
		{name: "a server without a key that has a price, to key", accounts: []Account{account("a", none), account("b", key)},
			prices: map[string]usage.Rates{"m": {Output: 1}}, want: []string{"a"}},
		{name: "key to a server without a key whose price is zero", accounts: []Account{account("a", key), account("b", none)},
			prices: map[string]usage.Rates{"m": {}}, want: []string{"a", "b"}, answered: true},
		{name: "key to a server that takes its key in a header", accounts: []Account{account("a", key), headed}, want: []string{"a"}},
		{name: "a token count", accounts: []Account{account("a", key), account("b", key)}, request: func(r *Request) { r.Count = true }, want: []string{"a", "b"}, answered: true},
		{name: "a lookup", accounts: []Account{account("a", key), account("b", key)}, request: func(r *Request) { r.Free = true }, want: []string{"a", "b"}, answered: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var chain []Step
			for _, a := range tc.accounts {
				chain = append(chain, Step{Model: "m", Accounts: []string{a.ID}})
			}
			cfg := tc.cfg
			cfg.Strategy, cfg.Chains = StrategyFillFirst, map[string][]Step{"asked": chain}
			h := newHarness(t, cfg, tc.accounts...)
			h.r.UsePrices(tc.prices)
			h.on(tc.accounts[0].ID, timedOut)
			for id, reply := range tc.replies {
				h.on(id, reply)
			}
			if tc.prepare != nil {
				tc.prepare(h)
			}
			req := h.req("asked")
			if tc.request != nil {
				tc.request(&req)
			}
			var last []bool
			req.Attempting = func(a Attempt) { last = append(last, a.LastChance) }
			ev := lastEvent(h.run(req))
			if !slices.Equal(h.attempts, tc.want) {
				t.Errorf("sent to %v, want %v", h.attempts, tc.want)
			}
			if len(tc.want) == 1 && !slices.Equal(last, []bool{true}) {
				t.Errorf("last chance %v, want the only allowed account to get the longest wait", last)
			}
			if tc.answered {
				if ev.Type != llm.EventFinish {
					t.Errorf("got %+v, want an answer", ev.Error)
				}
				return
			}
			if tc.unpaid {
				if e := ev.Error; e == nil || e.Code != llm.CodeExtensionTimeout || e.Message != "nothing came" || PaidTwiceIfRetried(e) {
					t.Errorf("got %+v, want the plain timeout", e)
				}
				return
			}
			if e := ev.Error; e == nil || e.ProviderCode != ProviderPaidTimeout || e.Status != 504 || e.Retryable || !PaidTwiceIfRetried(e) ||
				!strings.Contains(e.Message, "may be charged a second time") || !strings.HasSuffix(e.Message, "nothing came") {
				t.Errorf("got %+v, want the timeout, saying that sending it again may be charged a second time", e)
			}
		})
	}
}
