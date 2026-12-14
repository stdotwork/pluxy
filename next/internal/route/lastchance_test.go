package route

import (
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/llm"
)

func TestAttemptSaysWhenRoutingCannotMoveTheRequestOn(t *testing.T) {
	timedOut := func() script {
		return fail(llm.Error{Code: llm.CodeExtensionTimeout, Status: http.StatusGatewayTimeout, Retryable: true, Scope: llm.ScopeEndpoint, Message: "timed out"})
	}
	upstreams := func(ids ...string) []Account {
		out := accts(ids...)
		for i := range out {
			out[i].ProxyURL = "http://proxy-" + out[i].ID
		}
		return out
	}
	for _, tc := range []struct {
		name     string
		cfg      Config
		accounts []Account
		prepare  func(h *harness)
		request  func(r *Request)
		want     []string
	}{
		{name: "one account", accounts: accts("a"), want: []string{"a"}},
		{name: "two accounts", accounts: accts("a", "b"), want: []string{"a", "b"}},
		{name: "a second timeout on one upstream ends the request", accounts: accts("a", "b", "c"), want: []string{"a", "b"}},
		{name: "a fourth timeout ends the request", accounts: upstreams("a", "b", "c", "d", "e"), want: []string{"a", "b", "c", "d"}},
		{name: "max_attempts", cfg: Config{MaxAttempts: 2}, accounts: upstreams("a", "b", "c"), want: []string{"a", "b"}},
		{name: "max_accounts", cfg: Config{MaxAccounts: 1}, accounts: upstreams("a", "b"), want: []string{"a"}},
		{name: "max_provider_attempts", cfg: Config{MaxProviderAttempts: pausedAfter(1)}, accounts: accts("a", "b"), want: []string{"a"}},
		{name: "pause_provider_after", cfg: Config{PauseProviderAfter: pausedAfter(1)}, accounts: accts("a", "b"), want: []string{"a"}},
		{name: "pinned", accounts: accts("a", "b"), request: func(r *Request) { r.Pin = "a" }, want: []string{"a"}},
		{name: "once", accounts: upstreams("a", "b"), request: func(r *Request) { r.Once = true }, want: []string{"a"}},
		{name: "the other account cooling", accounts: upstreams("a", "b"), prepare: func(h *harness) {
			h.on("b", rateLimited(time.Minute))
			r := h.req("m")
			r.Pin = "b"
			h.run(r)
			h.attempts = nil
		}, want: []string{"a"}},
		{name: "fallback chain", cfg: Config{Chains: opusChain()}, accounts: chainAccounts()[1:], want: []string{"c2", "x1"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := tc.cfg
			cfg.Strategy = StrategyFillFirst
			h := newHarness(t, cfg, tc.accounts...)
			if tc.prepare != nil {
				tc.prepare(h)
			}
			for _, a := range tc.accounts {
				h.on(a.ID, timedOut())
			}
			model := "m"
			if tc.cfg.Chains != nil {
				model = "opus"
			}
			r := h.req(model)
			var last []bool
			r.Attempting = func(a Attempt) { last = append(last, a.LastChance) }
			if tc.request != nil {
				tc.request(&r)
			}
			if ev := lastEvent(h.run(r)); ev.Error == nil || ev.Error.Code != llm.CodeExtensionTimeout {
				t.Fatalf("ended with %+v, want the last timeout", ev)
			}
			h.wantAttempts(tc.want...)
			want := make([]bool, len(tc.want))
			want[len(want)-1] = true
			if !slices.Equal(last, want) {
				t.Errorf("LastChance per attempt %v, want %v: only the attempt routing could not move on from is the last chance", last, want)
			}
		})
	}
}
