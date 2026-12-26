package route

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/sdk/format/openairesponses"
	"github.com/stdotwork/pluxy/sdk/llm"
)

func serverError() script {
	return fail(llm.Error{Code: llm.CodeUpstream, Status: 500, Scope: llm.ScopeEndpoint, Message: "upstream returned 500 Internal Server Error"})
}

func unreachable() script {
	return fail(llm.Error{Code: llm.CodeUnavailable, Retryable: true, Scope: llm.ScopeEndpoint, Message: "upstream unreachable: dial tcp: connection refused"})
}

func noBlocks(cfg Config) Config {
	cfg.TransientErrorCooldownMS = -1
	return cfg
}

func pausedAfter(n int) *int { return &n }

func (h *harness) failing(ids []string, n int, reply func() script) {
	h.t.Helper()
	for range n {
		for _, id := range ids {
			h.on(id, reply())
		}
		evs := h.run(h.req("m"))
		if last := evs[len(evs)-1]; last.Type != llm.EventError {
			h.t.Fatalf("request served: %+v", last)
		}
	}
	for _, id := range ids {
		h.on(id, ok())
	}
}

func wantPaused(t *testing.T, evs []llm.Event) *llm.Error {
	t.Helper()
	e := evs[len(evs)-1].Error
	if e == nil || e.ProviderCode != ProviderPaused || e.Status != 503 || e.Code != llm.CodeUnavailable || e.RetryAfterMS <= 0 {
		t.Fatalf("got %+v, want the provider_paused error", evs[len(evs)-1])
	}
	return e
}

func TestProviderPausedAfterFiveFailuresInARow(t *testing.T) {
	routed := []Account{{ID: "a", Extension: "pluxy/x", Settings: []byte(`{"base_url":"https://up.example"}`)},
		{ID: "b", Extension: "pluxy/x", Settings: []byte(`{"base_url":"https://up.example"}`)}}
	h := newHarness(t, noBlocks(Config{}), routed...)
	h.failing([]string{"a", "b"}, 5, serverError)
	h.wantAttempts("a", "b", "a", "b", "a")
	e := wantPaused(t, h.run(h.req("m")))
	if e.RetryAfterMS != pauseFor.Milliseconds() || !strings.Contains(e.Message, "failed 5 times in a row") || !strings.Contains(e.Message, "500") {
		t.Errorf("paused error = %+v, want the first pause and the cause", e)
	}
	if len(h.attempts) != 5 {
		t.Errorf("attempts = %v, want none while paused", h.attempts)
	}
	if again := wantPaused(t, h.run(h.req("m"))); again.Paused != "pluxy/x" {
		t.Errorf("paused error names %q, want the paused provider pluxy/x", again.Paused)
	}
	for _, id := range []string{"a", "b"} {
		got := h.r.state.Health(Account{ID: id}, h.now, Hold{})
		if got.State != HealthCooling || got.Until == nil || got.Until.Sub(h.now) != pauseFor || !strings.Contains(got.Why, "paused") {
			t.Errorf("health of %s = %+v, want cooling for the first pause, paused", id, got)
		}
		rt := h.r.state.Runtime(Account{ID: id}, h.now)
		if len(rt.Cooldowns) != 1 || rt.Cooldowns[0].Scope != ScopeProvider || !rt.CooldownUntil.Equal(h.now.Add(pauseFor)) {
			t.Errorf("runtime of %s = %+v, want one provider cooldown", id, rt)
		}
	}
}

func TestAPausedProvidersAccountsAreLeftOutAsPaused(t *testing.T) {
	routed := []Account{{ID: "a", Extension: "pluxy/x", Settings: []byte(`{"base_url":"https://up.example"}`)},
		{ID: "b", Extension: "pluxy/x", Settings: []byte(`{"base_url":"https://up.example"}`)}}
	h := newHarness(t, noBlocks(Config{}), routed...)
	h.failing([]string{"a", "b"}, 5, serverError)
	h.r.state.failure(h.account("a"), "other", 0, &llm.Error{Code: llm.CodeQuota, Status: 429, Scope: llm.ScopeModel, RetryAfterMS: (2 * time.Hour).Milliseconds(), QuotaWindowMinutes: 300}, h.now, 0)
	e := wantPaused(t, h.run(h.req("m")))
	if e.Routed == nil || len(e.Routed.LeftOut) != 2 {
		t.Fatalf("routed = %+v, want both accounts left out", e.Routed)
	}
	for _, l := range e.Routed.LeftOut {
		if l.State != LeftPaused || l.Until == nil || l.Until.Sub(h.now) != pauseFor {
			t.Errorf("left out %+v, want the first pause", l)
		}
	}
}

func TestRequestErrorsNeverPauseAProvider(t *testing.T) {
	h := newHarness(t, noBlocks(Config{}), accts("a")...)
	h.failing([]string{"a"}, 8, func() script {
		return fail(llm.Error{Code: llm.CodeInvalidRequest, Status: 400, Scope: llm.ScopeRequest, Message: "bad request"})
	})
	h.failing([]string{"a"}, 8, func() script {
		return fail(llm.Error{Code: llm.CodeRateLimit, Status: 429, Scope: llm.ScopeModel})
	})
	h.now = h.now.Add(time.Hour)
	h.runOK("m")
}

func TestUnfinishedStreamNeitherCoolsNorPausesProvider(t *testing.T) {
	_, err := openairesponses.NewStreamDecoder().Close()
	var unfinished *llm.Error
	if !errors.As(err, &unfinished) {
		t.Fatalf("Close() err = %v, want *llm.Error", err)
	}

	t.Run("request-scoped unfinished stream", func(t *testing.T) {
		h := newHarness(t, Config{}, accts("a")...)
		h.failing([]string{"a"}, 6, func() script { return fail(*unfinished) })
		if got := h.r.state.Health(Account{ID: "a"}, h.now, Hold{}); got.State != HealthOK {
			t.Fatalf("health = %+v, want %s", got, HealthOK)
		}
		if rt := h.r.state.Runtime(Account{ID: "a"}, h.now); len(rt.Cooldowns) != 0 {
			t.Fatalf("cooldowns = %+v, want none", rt.Cooldowns)
		}
		h.runOK("m")
	})

	t.Run("a stream cut after it started", func(t *testing.T) {
		h := newHarness(t, Config{}, accts("a")...)
		cut := func() script {
			return script{start(),
				{Type: llm.EventItemStart, Index: 0, Item: &llm.ItemStart{Kind: llm.ItemMessage}},
				{Type: llm.EventTextDelta, Index: 0, Delta: "par"},
				{Type: llm.EventError, Error: unfinished}}
		}
		h.failing([]string{"a"}, 6, cut)
		if got := h.r.state.Health(Account{ID: "a"}, h.now, Hold{}); got.State != HealthOK {
			t.Fatalf("health = %+v, want %s", got, HealthOK)
		}
		if rt := h.r.state.Runtime(Account{ID: "a"}, h.now); len(rt.Cooldowns) != 0 {
			t.Fatalf("cooldowns = %+v, want none", rt.Cooldowns)
		}
		h.runOK("m")
	})

	t.Run("unscoped upstream error still cools and pauses", func(t *testing.T) {
		unscoped := *unfinished
		unscoped.Scope = ""

		hCool := newHarness(t, Config{}, accts("a")...)
		hCool.failing([]string{"a"}, 1, func() script { return fail(unscoped) })
		if got := hCool.r.state.Health(Account{ID: "a"}, hCool.now, Hold{}); got.State != HealthCooling {
			t.Fatalf("health = %+v, want %s", got, HealthCooling)
		}
		if rt := hCool.r.state.Runtime(Account{ID: "a"}, hCool.now); len(rt.Cooldowns) != 1 || rt.Cooldowns[0].Scope != llm.ScopeEndpoint {
			t.Fatalf("cooldowns = %+v, want one %s cooldown", rt.Cooldowns, llm.ScopeEndpoint)
		}

		hPause := newHarness(t, noBlocks(Config{}), accts("a")...)
		hPause.failing([]string{"a"}, 5, func() script { return fail(unscoped) })
		wantPaused(t, hPause.run(hPause.req("m")))
	})
}

func TestAnAnswerResetsTheCount(t *testing.T) {
	h := newHarness(t, noBlocks(Config{}), accts("a")...)
	h.failing([]string{"a"}, 4, serverError)
	h.runOK("m")
	h.failing([]string{"a"}, 4, serverError)
	h.on("a", fail(llm.Error{Code: llm.CodeInvalidRequest, Status: 400, Scope: llm.ScopeRequest}), ok())
	h.run(h.req("m"))
	h.failing([]string{"a"}, 4, serverError)
	h.runOK("m")
}

func TestAPausedProviderIsTriedAgainByOneRequest(t *testing.T) {
	h := newHarness(t, noBlocks(Config{}), accts("a", "b")...)
	h.failing([]string{"a", "b"}, 5, serverError)
	h.now = h.now.Add(pauseFor)
	var during []llm.Event
	h.onAttempt = func(string) {
		h.onAttempt = nil
		during = h.run(h.req("m"))
	}
	h.on("a", serverError(), ok())
	h.on("b", serverError(), ok())
	h.run(h.req("m"))
	wantPaused(t, during)
	e := wantPaused(t, h.run(h.req("m")))
	if e.RetryAfterMS != (2*pauseFor).Milliseconds() || !strings.Contains(e.Message, "failed 6 times in a row") {
		t.Errorf("after a failed try: %+v, want twice the first pause and the sixth failure counted", e)
	}
	h.on("a", ok())
	h.on("b", ok())
	h.now = h.now.Add(2 * pauseFor)
	h.runOK("m")
	h.runOK("m")
	h.runOK("m")
	if got := h.r.state.Health(Account{ID: "a"}, h.now, Hold{}); got.State != HealthOK {
		t.Errorf("health after the provider answered = %+v", got)
	}
}

func TestAProviderPausesOnlyItsOwnUpstream(t *testing.T) {
	other := Account{ID: "c", Settings: []byte(`{"base_url": "https://elsewhere.example"}`)}
	same := Account{ID: "d", Settings: []byte(`{"base_url":"https://up.example", "model_level_cooling": true}`)}
	first := Account{ID: "a", Settings: []byte(`{ "base_url" : "https://up.example" }`)}
	h := newHarness(t, noBlocks(Config{Strategy: StrategyFillFirst}), first, same, other)
	h.failing([]string{"a"}, 5, serverError)
	h.runOK("m")
	h.wantAttempts("a", "a", "a", "a", "a", "c")
	if got := h.r.state.Health(same, h.now, Hold{}); got.State != HealthCooling {
		t.Errorf("an account of the same upstream: %+v, want it paused too", got)
	}
}

func TestPausingCanBeTurnedOff(t *testing.T) {
	h := newHarness(t, noBlocks(Config{PauseProviderAfter: pausedAfter(0)}), accts("a")...)
	h.failing([]string{"a"}, 10, serverError)
	h.runOK("m")
}

func TestClearingAnAccountEndsItsProvidersPause(t *testing.T) {
	h := newHarness(t, noBlocks(Config{}), accts("a")...)
	h.failing([]string{"a"}, 5, serverError)
	if n := h.r.state.Reset(Account{ID: "a"}, h.now); n != 1 {
		t.Errorf("reset cleared %d, want the pause", n)
	}
	h.runOK("m")
}

func TestProviderAttemptsAreCappedPerRequest(t *testing.T) {
	ids := []string{"a", "b", "c", "d", "e"}
	h := newHarness(t, noBlocks(Config{PauseProviderAfter: pausedAfter(0)}), accts(ids...)...)
	for _, id := range ids {
		h.on(id, unreachable())
	}
	h.run(h.req("m"))
	h.wantAttempts("a", "b", "c")

	h = newHarness(t, noBlocks(Config{PauseProviderAfter: pausedAfter(0), MaxProviderAttempts: pausedAfter(0)}), accts(ids...)...)
	for _, id := range ids {
		h.on(id, unreachable())
	}
	h.run(h.req("m"))
	h.wantAttempts(ids...)

	h = newHarness(t, noBlocks(Config{}), accts(ids...)...)
	for _, id := range ids[:4] {
		h.on(id, rateLimited(time.Minute))
	}
	h.runOK("m")
	h.wantAttempts(ids...)
}

func TestPauseSettingsAreChecked(t *testing.T) {
	for _, cfg := range []Config{{PauseProviderAfter: pausedAfter(-1)}, {MaxProviderAttempts: pausedAfter(-1)}} {
		if err := cfg.Validate(); err == nil {
			t.Errorf("%+v validated", cfg)
		}
	}
}

func upstreamFails(t *testing.T, s *State, a *Account, now time.Time, n int, e *llm.Error) {
	t.Helper()
	for range n {
		seq, ok := s.reserve(a, "m", now)
		if !ok {
			t.Fatalf("%s refused before its upstream paused", a.ID)
		}
		s.upstreamOutcome(a, seq, e, now, defaultPauseAfter, false)
		s.end(a, seq)
	}
}

var upstream500 = &llm.Error{Code: llm.CodeUpstream, Status: 500, Scope: llm.ScopeEndpoint}

func reserveMany(t *testing.T, s *State, a *Account, now time.Time, n int) []uint64 {
	t.Helper()
	seqs := make([]uint64, n)
	for i := range seqs {
		seq, ok := s.reserve(a, "m", now)
		if !ok {
			t.Fatalf("request %d of %d was refused", i+1, n)
		}
		seqs[i] = seq
	}
	return seqs
}

func TestRequestsCutTogetherCountAsOneFailure(t *testing.T) {
	for _, n := range []int{4, 5, 30} {
		for _, newestFirst := range []bool{false, true} {
			s, now := NewState(), time.Unix(1_700_000_000, 0)
			a, b := &Account{ID: "a", upstream: "x"}, &Account{ID: "b", upstream: "x", Lent: true}
			accounts := []*Account{a, b}
			seqs := reserveMany(t, s, a, now, n)
			if newestFirst {
				slices.Reverse(seqs)
			}
			for i, seq := range seqs {
				counted, skipped := s.upstreamOutcome(accounts[i%2], seq, upstream500, now, defaultPauseAfter, false)
				if counted != (i == 0) || skipped != (i > 0) {
					t.Errorf("%d cut, newest first %v: failure %d counted %v, skipped %v; want only the first counted", n, newestFirst, i+1, counted, skipped)
				}
			}
			if got := s.pauses["x"].fails; got != 1 {
				t.Errorf("%d cut, newest first %v: counted %d failures, want 1", n, newestFirst, got)
			}
			upstreamFails(t, s, a, now, defaultPauseAfter-1, upstream500)
			if _, ok := s.reserve(a, "m", now); ok {
				t.Errorf("%d cut, newest first %v: four more failures in a row did not pause the upstream", n, newestFirst)
			}
		}
	}
}

func TestConcurrentRequestsToADeadUpstreamPauseItInFiveRoundTrips(t *testing.T) {
	const streams = 30
	for _, tc := range []struct {
		name string
		step int
	}{
		{"all fail at once", streams},
		{"failures spread over the round trip", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, now := NewState(), time.Unix(1_700_000_000, 0)
			a := &Account{ID: "a", upstream: "x"}
			flying := reserveMany(t, s, a, now, streams)
			for failures := 0; failures <= defaultPauseAfter*streams; failures += tc.step {
				ended := flying[:tc.step]
				flying = flying[tc.step:]
				for _, seq := range ended {
					s.upstreamOutcome(a, seq, upstream500, now, defaultPauseAfter, false)
					s.end(a, seq)
				}
				for range ended {
					seq, ok := s.reserve(a, "m", now)
					if !ok {
						return
					}
					flying = append(flying, seq)
				}
			}
			t.Errorf("no pause after %d round trips of %d requests", defaultPauseAfter, streams)
		})
	}
}

func TestAHungUpstreamPausesSoonAfterTheFirstTimeout(t *testing.T) {
	const timeout, every = time.Minute, 200 * time.Millisecond
	s, start := NewState(), time.Unix(1_700_000_000, 0)
	a := &Account{ID: "a", upstream: "x"}
	flying := reserveMany(t, s, a, start, int(timeout/every))
	for i, seq := range flying {
		now := start.Add(timeout + time.Duration(i)*every)
		s.upstreamOutcome(a, seq, upstream500, now, defaultPauseAfter, false)
		if !s.pauses["x"].until.IsZero() {
			if took := now.Sub(start); took != timeout+(defaultPauseAfter-1)*incidentWindow {
				t.Errorf("paused after %v, want one window between the counted timeouts", took)
			}
			return
		}
	}
	t.Error("a minute of timeouts did not pause the upstream")
}

func TestAnIncidentSpreadOverTenSecondsDoesNotPause(t *testing.T) {
	s, start := NewState(), time.Unix(1_700_000_000, 0)
	a := &Account{ID: "a", upstream: "x"}
	seqs := reserveMany(t, s, a, start, 101)
	for i, seq := range seqs {
		s.upstreamOutcome(a, seq, upstream500, start.Add(time.Duration(i)*100*time.Millisecond), defaultPauseAfter, false)
	}
	if got := s.pauses["x"].fails; got != 4 {
		t.Errorf("counted %d failures over ten seconds, want 4", got)
	}
	if _, ok := s.reserve(a, "m", start.Add(10*time.Second)); !ok {
		t.Error("connections that died over ten seconds paused the upstream")
	}
}

func TestAFailureAtTheEndOfTheIncidentWindowCounts(t *testing.T) {
	for _, tc := range []struct {
		after time.Duration
		want  int
	}{{incidentWindow - time.Nanosecond, 1}, {incidentWindow, 2}} {
		s, now := NewState(), time.Unix(1_700_000_000, 0)
		a := &Account{ID: "a", upstream: "x"}
		seqs := reserveMany(t, s, a, now, 2)
		s.upstreamOutcome(a, seqs[0], upstream500, now, defaultPauseAfter, false)
		s.upstreamOutcome(a, seqs[1], upstream500, now.Add(tc.after), defaultPauseAfter, false)
		if got := s.pauses["x"].fails; got != tc.want {
			t.Errorf("a request under way failed %v after the counted failure: counted %d, want %d", tc.after, got, tc.want)
		}
	}
}

func TestRetriesOfRequestsCutTogetherPauseADeadUpstream(t *testing.T) {
	const streams, try = 30, 400 * time.Millisecond
	h := newHarness(t, noBlocks(Config{}), accts("a")...)
	a, start := h.account("a"), h.now
	calls := make([]*call, streams)
	for i := range calls {
		calls[i] = &call{r: h.r}
	}
	for h.now.Sub(start) < 2*incidentWindow {
		seqs := reserveMany(t, h.r.state, a, h.now, streams)
		h.now = h.now.Add(try)
		for i, c := range calls {
			c.upstreamOutcome(a, seqs[i], upstream500)
			h.r.state.end(a, seqs[i])
		}
		p := h.r.state.pauses[a.upstreamKey()]
		if took := h.now.Sub(start); took < incidentWindow && p.fails != 1 {
			t.Fatalf("counted %d failures after %v, want 1 while the retries are quick", p.fails, took)
		}
		if !p.until.IsZero() {
			return
		}
	}
	t.Errorf("%d requests retried for %v without a pause", streams, h.now.Sub(start))
}

func TestRequestsCutTogetherCountLikeOneRequestOnEveryAccount(t *testing.T) {
	const streams = 30
	for _, n := range []int{2, 3} {
		h := newHarness(t, noBlocks(Config{}), accts([]string{"a", "b", "c"}[:n]...)...)
		calls := make([]*call, streams)
		for i := range calls {
			calls[i] = &call{r: h.r}
		}
		for try := range n {
			seqs := reserveMany(t, h.r.state, h.account("a"), h.now, streams)
			for i, c := range calls {
				h.now = h.now.Add(time.Millisecond)
				c.upstreamOutcome(h.account([]string{"a", "b", "c"}[(i+try)%n]), seqs[i], upstream500)
			}
		}
		if got := h.r.state.pauses[h.account("a").upstreamKey()].fails; got != n {
			t.Errorf("%d accounts: counted %d failures, want %d, one for each account the counted request tried", n, got, n)
		}
	}
}

func TestARequestCutInASecondWaveAddsNothingWithItsQuickRetry(t *testing.T) {
	h := newHarness(t, noBlocks(Config{}), accts("a", "b")...)
	a, b := h.account("a"), h.account("b")
	waiting := &call{r: h.r}
	for wave := 1; wave <= 2; wave++ {
		seqs := reserveMany(t, h.r.state, a, h.now, 2)
		(&call{r: h.r}).upstreamOutcome(a, seqs[0], upstream500)
		waiting.upstreamOutcome(a, seqs[1], upstream500)
		h.now = h.now.Add(20 * time.Millisecond)
		retry := reserveMany(t, h.r.state, b, h.now, 1)
		waiting.upstreamOutcome(b, retry[0], upstream500)
		if got := h.r.state.pauses[a.upstreamKey()].fails; got != wave {
			t.Errorf("wave %d: counted %d failures, want %d, one for each wave", wave, got, wave)
		}
		h.now = h.now.Add(10 * time.Second)
	}
}

func TestAnIncidentAfterAnAnswerIsCountedAnew(t *testing.T) {
	s, now := NewState(), time.Unix(1_700_000_000, 0)
	a := &Account{ID: "a", upstream: "x"}
	seqs := reserveMany(t, s, a, now, 6)
	s.upstreamOutcome(a, seqs[0], upstream500, now, defaultPauseAfter, false)
	s.upstreamOutcome(a, seqs[1], nil, now, defaultPauseAfter, false)
	for _, seq := range seqs[2:] {
		s.upstreamOutcome(a, seq, upstream500, now, defaultPauseAfter, false)
	}
	if got := s.pauses["x"].fails; got != 1 {
		t.Errorf("counted %d failures after the answer, want 1", got)
	}
}

func TestACancelledProbeEndsOnTheUpstreamItWasSentTo(t *testing.T) {
	s, now := NewState(), time.Unix(1_700_000_000, 0)
	a, b := &Account{ID: "a", upstream: "x"}, &Account{ID: "b", upstream: "x"}
	s.knowUpstreams([]*Account{a, b})
	upstreamFails(t, s, a, now, 5, upstream500)
	now = now.Add(pauseFor)
	seq, ok := s.reserve(a, "m", now)
	if !ok {
		t.Fatal("no request was let through after the pause")
	}
	s.knowUpstreams([]*Account{{ID: "a", upstream: "y"}, b})
	s.end(a, seq)
	if _, ok := s.reserve(b, "m", now); !ok {
		t.Error("the upstream stayed held after its probe was cancelled")
	}
}

func TestAnOlderFailureAfterANewerAnswerDoesNotCount(t *testing.T) {
	s, now := NewState(), time.Unix(1_700_000_000, 0)
	a := &Account{ID: "a", upstream: "x"}
	older, _ := s.reserve(a, "m", now)
	newer, _ := s.reserve(a, "m", now)
	s.upstreamOutcome(a, newer, nil, now, 1, false)
	s.upstreamOutcome(a, older, upstream500, now, 1, false)
	if _, ok := s.reserve(a, "m", now); !ok {
		t.Error("a failure older than an answer paused the upstream")
	}
}

func TestAFailureOlderThanAnAnswerIsNotCounted(t *testing.T) {
	s, now := NewState(), time.Unix(1_700_000_000, 0)
	a := &Account{ID: "a", upstream: "x"}
	older, _ := s.reserve(a, "m", now)
	newer, _ := s.reserve(a, "m", now)
	s.upstreamOutcome(a, newer, nil, now, 1, false)
	if counted, _ := s.upstreamOutcome(a, older, upstream500, now, 1, false); counted {
		t.Error("a failure older than an answer was reported as counted")
	}
}

func TestARepeatFailureKeepsAnOlderAnswerFromResettingTheCount(t *testing.T) {
	s, now := NewState(), time.Unix(1_700_000_000, 0)
	a := &Account{ID: "a", upstream: "x"}
	first, _ := s.reserve(a, "m", now)
	answer, _ := s.reserve(a, "m", now)
	repeat, _ := s.reserve(a, "m", now)
	s.upstreamOutcome(a, first, upstream500, now, 2, false)
	s.upstreamOutcome(a, repeat, upstream500, now, 2, true)
	s.upstreamOutcome(a, answer, nil, now, 2, false)
	last, _ := s.reserve(a, "m", now)
	s.upstreamOutcome(a, last, upstream500, now, 2, false)
	if _, ok := s.reserve(a, "m", now); ok {
		t.Error("an answer older than a repeat failure reset the count")
	}
}

func TestAProbeThatFailsAgainInItsRequestStillCounts(t *testing.T) {
	s, now := NewState(), time.Unix(1_700_000_000, 0)
	a := &Account{ID: "a", upstream: "x"}
	upstreamFails(t, s, a, now, defaultPauseAfter, upstream500)
	now = now.Add(pauseFor)
	probe, ok := s.reserve(a, "m", now)
	if !ok {
		t.Fatal("no request was let through after the pause")
	}
	if counted, _ := s.upstreamOutcome(a, probe, upstream500, now, defaultPauseAfter, true); !counted {
		t.Error("the probe's failure was not counted")
	}
	s.end(a, probe)
	if _, ok := s.reserve(a, "m", now); ok {
		t.Error("a failed probe did not pause the upstream again")
	}
}

func TestAProviderShowsPausedWhileItsProbeRuns(t *testing.T) {
	s, now := NewState(), time.Unix(1_700_000_000, 0)
	a, b := &Account{ID: "a", upstream: "x"}, &Account{ID: "b", upstream: "x"}
	s.knowUpstreams([]*Account{a, b})
	upstreamFails(t, s, a, now, 5, upstream500)
	now = now.Add(pauseFor)
	if _, ok := s.reserve(a, "m", now); !ok {
		t.Fatal("no request was let through after the pause")
	}
	if got := s.Health(Account{ID: "b"}, now, Hold{}); got.State != HealthCooling || got.Until == nil || !got.Until.After(now) {
		t.Errorf("health while the probe runs = %+v, want cooling", got)
	}
	if rt := s.Runtime(Account{ID: "b"}, now); len(rt.Cooldowns) != 1 || rt.Cooldowns[0].Scope != ScopeProvider {
		t.Errorf("runtime while the probe runs = %+v, want the provider cooldown", rt)
	}
}

func TestAnUnsupportedErrorNeitherCountsNorResets(t *testing.T) {
	s, now := NewState(), time.Unix(1_700_000_000, 0)
	a := &Account{ID: "a", upstream: "x"}
	upstreamFails(t, s, a, now, 4, upstream500)
	upstreamFails(t, s, a, now, 1, &llm.Error{Code: llm.CodeUnsupported, Status: 400, Scope: llm.ScopeCredential})
	upstreamFails(t, s, a, now, 1, upstream500)
	if _, ok := s.reserve(a, "m", now); ok {
		t.Error("a request the extension refused itself reset the count of upstream failures")
	}
}

func TestIdlePauseRecordsAreDropped(t *testing.T) {
	s, now := NewState(), time.Unix(1_700_000_000, 0)
	s.lastSweep = now
	gone, paused, waiting := &Account{ID: "gone", upstream: "old"}, &Account{ID: "p", upstream: "down"}, &Account{ID: "w", upstream: "busy"}
	upstreamFails(t, s, gone, now, 1, upstream500)
	upstreamFails(t, s, paused, now, 5, upstream500)
	held, _ := s.reserve(waiting, "m", now)
	upstreamFails(t, s, waiting, now, 1, upstream500)
	s.mu.Lock()
	if len(s.pauses) != 3 {
		t.Fatalf("%d pause records, want 3", len(s.pauses))
	}
	s.mu.Unlock()

	now = now.Add(stateIdle + 2*sweepEvery)
	if _, ok := s.reserve(&Account{ID: "other", upstream: "other"}, "m", now); !ok {
		t.Fatal("an unrelated account was refused")
	}
	s.mu.Lock()
	_, keptOld := s.pauses["old"]
	_, keptDown := s.pauses["down"]
	_, keptBusy := s.pauses["busy"]
	s.mu.Unlock()
	if keptOld || keptDown || !keptBusy {
		t.Errorf("after an idle hour: old kept %v, down kept %v, busy kept %v; want only busy, whose older request still runs", keptOld, keptDown, keptBusy)
	}
	s.end(waiting, held)
}

func TestAPauseSharedThroughAnEndpointNamesTheProviderOfTheAccountLeftOut(t *testing.T) {
	h := newHarness(t, noBlocks(Config{}),
		Account{ID: "a", Extension: "pluxy/x", Endpoint: "shared"},
		Account{ID: "b", Extension: "pluxy/y", Endpoint: "shared", Models: []ModelEntry{{Name: "n"}}})
	h.failing([]string{"a"}, 5, serverError)
	for range 5 {
		h.run(h.req("m"))
	}
	if e := wantPaused(t, h.run(h.req("n"))); e.Paused != "pluxy/y" {
		t.Errorf("paused error names %q, want pluxy/y, the provider of the only account that serves n", e.Paused)
	}
}

func TestPausesStartShortAndGrowToFiveMinutes(t *testing.T) {
	var got []time.Duration
	for level := range 8 {
		got = append(got, pauseLength(level))
	}
	want := []time.Duration{5 * time.Second, 10 * time.Second, 20 * time.Second, 40 * time.Second, 80 * time.Second,
		160 * time.Second, 5 * time.Minute, 5 * time.Minute}
	if !slices.Equal(got, want) {
		t.Errorf("pauses = %v, want %v", got, want)
	}
}
