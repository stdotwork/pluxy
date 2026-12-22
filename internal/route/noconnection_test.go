package route

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/sdk/llm"
)

func dialFails() *llm.Error {
	return unreachable()[0].Error
}

func TestAnOutageHoldsTwoSecondsAtATimeHoweverLong(t *testing.T) {
	for _, outage := range []time.Duration{noConnectionCooldown, time.Minute, time.Hour, 24 * time.Hour} {
		h := newHarness(t, Config{}, accts("a")...)
		h.on("a", unreachable())
		holds := int(outage / noConnectionCooldown)
		for range holds {
			h.run(h.req("m"))
			e := lastError(t, h.run(h.req("m")))
			if e.ProviderCode != "model_cooldown" || e.RetryAfterMS != noConnectionCooldown.Milliseconds() {
				t.Fatalf("%v outage: %+v, want model_cooldown for %v", outage, e, noConnectionCooldown)
			}
			h.now = h.now.Add(noConnectionCooldown)
		}
		if len(h.attempts) != holds {
			t.Errorf("%v outage: %d attempts in %d holds, want one each", outage, len(h.attempts), holds)
		}
		h.on("a", ok())
		h.runOK("m")
	}
}

func TestAnOutageOfDozensOfAccountsEndsForAllAtOnce(t *testing.T) {
	const accounts = 24
	var routed []Account
	for i := range accounts {
		routed = append(routed, Account{ID: fmt.Sprint(i), Extension: "pluxy/x"})
	}
	h := newHarness(t, Config{}, routed...)
	for _, a := range routed {
		h.on(a.ID, unreachable())
	}
	for range 5 * accounts {
		h.run(h.req("m"))
	}
	if len(h.attempts) != accounts {
		t.Errorf("%d attempts within one hold, want one for each of %d accounts", len(h.attempts), accounts)
	}
	h.now = h.now.Add(noConnectionCooldown)
	h.attempts = nil
	for _, a := range routed {
		h.on(a.ID, ok())
	}
	for range accounts {
		h.runOK("m")
	}
	if served := slices.Compact(slices.Sorted(slices.Values(h.attempts))); len(served) != accounts {
		t.Errorf("%d accounts served after the outage, want %d", len(served), accounts)
	}
}

func TestAnOutagesHoldIsNotSaved(t *testing.T) {
	h := newHarness(t, Config{}, accts("a")...)
	h.failing([]string{"a"}, 1, unreachable)
	if saved := h.r.state.Saved(h.now); len(saved) != 0 {
		t.Errorf("saved %+v, want nothing a clock set wrong after a restart could stretch", saved)
	}
}

func TestAnOutageLeavesTheBackoffOfRealFailuresAlone(t *testing.T) {
	h := newHarness(t, Config{}, accts("a")...)
	h.failing([]string{"a"}, 1, serverError)
	first := h.r.state.Runtime(Account{ID: "a"}, h.now).CooldownUntil.Sub(h.now)

	h = newHarness(t, Config{}, accts("a")...)
	for range 10 {
		h.failing([]string{"a"}, 1, unreachable)
		h.now = h.now.Add(noConnectionCooldown)
	}
	h.failing([]string{"a"}, 1, serverError)
	if got := h.r.state.Runtime(Account{ID: "a"}, h.now).CooldownUntil.Sub(h.now); got != first {
		t.Errorf("a server error after an outage cools for %v, want %v as without one", got, first)
	}
}

func TestAnOutageNeitherCountsTowardAPauseNorResetsTheCount(t *testing.T) {
	h := newHarness(t, noBlocks(Config{}), accts("a")...)
	h.failing([]string{"a"}, 4, serverError)
	h.failing([]string{"a"}, 20, unreachable)
	h.failing([]string{"a"}, 1, serverError)
	wantPaused(t, h.run(h.req("m")))
}

func TestAnOutageDuringAPausesTryDoesNotLengthenThePause(t *testing.T) {
	h := newHarness(t, Config{}, accts("a")...)
	for range 5 {
		h.failing([]string{"a"}, 1, serverError)
		h.now = h.now.Add(time.Minute)
	}
	h.failing([]string{"a"}, 1, unreachable)
	h.now = h.now.Add(noConnectionCooldown)
	h.runOK("m")
}

func TestASlowDialKeepsTheOrdinaryBackoffAndPause(t *testing.T) {
	h := newHarness(t, noBlocks(Config{}), accts("a")...)
	h.onAttempt = func(string) { h.now = h.now.Add(30 * time.Second) }
	h.failing([]string{"a"}, 5, unreachable)
	if e := wantPaused(t, h.run(h.req("m"))); e.RetryAfterMS != time.Minute.Milliseconds() {
		t.Errorf("paused for %d ms, want a minute", e.RetryAfterMS)
	}
}

func TestAnOutageKeepsTheConfiguredCooldown(t *testing.T) {
	h := newHarness(t, Config{TransientErrorCooldownMS: 30_000}, accts("a")...)
	h.failing([]string{"a"}, 1, unreachable)
	if got := h.r.state.Runtime(Account{ID: "a"}, h.now).CooldownUntil.Sub(h.now); got != 30*time.Second {
		t.Errorf("cooldown = %v, want the configured 30s", got)
	}
}

func TestOnlyAFailureToConnectIsAnOutage(t *testing.T) {
	if !neverConnected(dialFails()) {
		t.Error("a failed dial is not taken as one")
	}
	for name, change := range map[string]func(*llm.Error){
		"broken after it was sent": func(e *llm.Error) { e.Retryable = false },
		"answered with a 503":      func(e *llm.Error) { e.Status = 503 },
		"told when to retry":       func(e *llm.Error) { e.RetryAfterMS = 1000 },
		"a timeout":                func(e *llm.Error) { e.Code = llm.CodeExtensionTimeout },
		"about the account":        func(e *llm.Error) { e.Scope = llm.ScopeCredential },
	} {
		e := dialFails()
		change(e)
		if neverConnected(e) {
			t.Errorf("%s: %+v is taken as a failed dial", name, e)
		}
	}
}
