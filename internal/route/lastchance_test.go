package route

import (
	"cmp"
	"context"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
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
	sharing := func(ids ...string) []Account {
		out := accts(ids...)
		for i := range out {
			out[i].Endpoint = "shared"
		}
		return out
	}
	coolingOff := true
	ownCoolingOff := sharing("a", "b")
	ownCoolingOff[0].DisableCooling = &coolingOff
	poolBeside := Account{ID: "b", ProxyURL: "http://proxy-b", Models: []ModelEntry{{Name: "m3", Alias: "pub"}}}
	steps := Account{ID: "a", Models: []ModelEntry{{Name: "x"}, {Name: "y"}}}
	for _, tc := range []struct {
		name     string
		cfg      Config
		model    string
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
		{name: "fallback chain", cfg: Config{Chains: opusChain()}, model: "opus", accounts: chainAccounts()[1:], want: []string{"c2", "x1"}},
		{name: "a pool on one account", model: "pub", accounts: []Account{pooled("a", "m1", "m2")}, want: []string{"a", "a"}},
		{name: "a pool beside another account", model: "pub", accounts: []Account{pooled("a", "m1", "m2"), poolBeside}, want: []string{"a", "a", "b"}},
		{name: "a shared endpoint", accounts: sharing("a", "b"), want: []string{"a"}},
		{name: "a shared endpoint, disable_cooling", cfg: Config{DisableCooling: true}, accounts: sharing("a", "b"), want: []string{"a", "b"}},
		{name: "a shared endpoint, the account's own disable_cooling", accounts: ownCoolingOff, want: []string{"a", "b"}},
		{name: "a shared endpoint, transient_error_cooldown_ms -1", cfg: noBlocks(Config{}), accounts: sharing("a", "b"), want: []string{"a", "b"}},
		{name: "chain steps on one account", cfg: Config{Chains: map[string][]Step{"c": {{Model: "x"}, {Model: "y"}}}}, model: "c", accounts: []Account{steps}, want: []string{"a"}},
		{name: "chain steps on one account, disable_cooling", cfg: Config{DisableCooling: true, Chains: map[string][]Step{"c": {{Model: "x"}, {Model: "y"}}}}, model: "c", accounts: []Account{steps}, want: []string{"a", "a"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := tc.cfg
			cfg.Strategy = StrategyFillFirst
			for i := range tc.accounts {
				tc.accounts[i].Kind = protocol.CredentialOAuth
			}
			h := newHarness(t, cfg, tc.accounts...)
			if tc.prepare != nil {
				tc.prepare(h)
			}
			for _, a := range tc.accounts {
				h.on(a.ID, timedOut())
			}
			r := h.req(cmp.Or(tc.model, "m"))
			var last, movable []bool
			r.Attempting = func(a Attempt) { last = append(last, a.LastChance) }
			r.Attempt = func(ctx context.Context, ext string, a protocol.Account, req llm.Request) Stream {
				movable = append(movable, req.MayMoveOn)
				return h.attempt(ctx, ext, a, req)
			}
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
			for i := range want {
				want[i] = !want[i]
			}
			if !slices.Equal(movable, want) {
				t.Errorf("MayMoveOn in the request per attempt %v, want %v: the extension's request says when routing could move on", movable, want)
			}
		})
	}
}

func TestAttemptCountsTheRoundRateLimitFloor(t *testing.T) {
	retry := 1
	h := newHarness(t, Config{Strategy: StrategyFillFirst, RequestRetry: &retry, MaxWaitMS: time.Minute.Milliseconds()}, accts("a", "b")...)
	timedOut := fail(llm.Error{Code: llm.CodeExtensionTimeout, Status: http.StatusGatewayTimeout, Retryable: true, Scope: llm.ScopeEndpoint, Message: "timed out"})
	h.on("a", rateLimited(time.Second), timedOut)
	h.on("b", rateLimited(time.Second))
	h.onAttempt = func(id string) {
		if id == "b" {
			h.now = h.now.Add(5 * time.Second)
		}
	}
	r := h.req("m")
	var last []bool
	r.Attempting = func(a Attempt) { last = append(last, a.LastChance) }
	h.run(r)
	h.wantAttempts("a", "b", "a")
	if len(last) != 3 || !last[2] {
		t.Errorf("LastChance per attempt %v: in the second round b is held back for 10 seconds after its rate limit, so a is the last chance", last)
	}
}

func TestRoutingSaysWhenItWaits(t *testing.T) {
	retry := 1
	for _, tc := range []struct {
		name string
		cfg  Config
	}{
		{"max_wait_ms", Config{MaxWaitMS: time.Minute.Milliseconds()}},
		{"request_retry round", Config{MaxWaitMS: time.Minute.Milliseconds(), RequestRetry: &retry}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, tc.cfg, accts("a")...)
			h.on("a", rateLimited(time.Second), ok())
			r := h.req("m")
			var sleptBefore []int
			r.Waiting = func() { sleptBefore = append(sleptBefore, len(h.slept)) }
			if ev := lastEvent(h.run(r)); ev.Type != llm.EventFinish {
				t.Fatalf("ended with %+v", ev)
			}
			h.wantAttempts("a", "a")
			if len(h.slept) != 1 || !slices.Equal(sleptBefore, []int{0}) {
				t.Errorf("slept %v, Waiting called before sleeps %v; want one call before the one wait", h.slept, sleptBefore)
			}
		})
	}
}

func TestARenewedOnlyAccountIsTriedAgainWithoutAHeaderLimit(t *testing.T) {
	h := newHarness(t, Config{Strategy: StrategyFillFirst}, Account{ID: "a", Managed: true})
	h.r.UseCredentials(&fakeCredentials{})
	h.on("a", fail(llm.Error{Code: llm.CodeAuth, Status: 401, Retryable: true, Scope: llm.ScopeCredential}), ok())
	r := h.req("m")
	var movable []bool
	r.Attempt = func(ctx context.Context, ext string, a protocol.Account, req llm.Request) Stream {
		movable = append(movable, req.MayMoveOn)
		return h.attempt(ctx, ext, a, req)
	}
	h.run(r)
	h.wantAttempts("a", "a")
	if !slices.Equal(movable, []bool{false, false}) {
		t.Errorf("MayMoveOn per attempt %v, want [false false]: the account is the only one, before and after its credential is renewed", movable)
	}
}
