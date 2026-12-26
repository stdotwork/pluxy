package route

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/sdk/llm"
)

func noAnswer() script {
	return fail(llm.Error{Code: llm.CodeExtensionTimeout, Status: http.StatusGatewayTimeout, Retryable: true, Scope: llm.ScopeEndpoint, Message: "upstream response header timeout after 1m0s"})
}

func (h *harness) triesOf(id string, requests int, every time.Duration) int {
	h.t.Helper()
	h.attempts = nil
	for range requests {
		h.runOK("m")
		h.now = h.now.Add(every)
	}
	n := 0
	for _, a := range h.attempts {
		if a == id {
			n++
		}
	}
	return n
}

func TestAnAccountThatDoesNotAnswerLetsOthersGoFirst(t *testing.T) {
	h := newHarness(t, Config{}, accts("a", "b")...)
	h.on("a", noAnswer(), noAnswer(), ok())
	h.runOK("m")
	h.wantAttempts("a", "b")
	h.now = h.now.Add(2 * time.Second)
	if n := h.triesOf("a", 11, 5*time.Second); n != 0 {
		t.Errorf("a got %d requests in the minute after it did not answer, want 0", n)
	}
	h.now = h.now.Add(5 * time.Second)
	if n := h.triesOf("a", 20, 5*time.Second); n != 1 {
		t.Errorf("a got %d requests in the 100 seconds after its first rest, want the one that checks it", n)
	}
	h.now = h.now.Add(time.Minute)
	if n := h.triesOf("a", 6, time.Second); n != 3 {
		t.Errorf("a got %d of 6 requests once it answers again, want its turns back", n)
	}
}

func TestOneRequestAtATimeChecksAnAccountThatDidNotAnswer(t *testing.T) {
	for name, answer := range map[string]script{
		"a reply":   ok(),
		"a refusal": fail(llm.Error{Code: llm.CodeInvalidRequest, Status: 400, Scope: llm.ScopeRequest}),
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, Config{}, accts("a", "b")...)
			h.on("a", noAnswer(), answer, ok())
			h.runOK("m")
			h.now = h.now.Add(2 * time.Minute)
			h.attempts = nil
			h.onAttempt = func(id string) {
				if id != "a" {
					return
				}
				h.onAttempt = nil
				for range 5 {
					h.runOK("m")
				}
			}
			for len(h.attempts) == 0 || !slices.Contains(h.attempts, "a") {
				h.run(h.req("m"))
			}
			checking := h.attempts[slices.Index(h.attempts, "a"):]
			if want := []string{"a", "b", "b", "b", "b", "b"}; !slices.Equal(checking, want) {
				t.Errorf("attempts = %v, want %v: the others go elsewhere while one checks a", checking, want)
			}
			if n := h.triesOf("a", 6, time.Second); n != 3 {
				t.Errorf("a got %d of 6 requests after it answered, want its turns back", n)
			}
		})
	}
}

func TestAnAccountThatAnsweredALaterRequestDoesNotRest(t *testing.T) {
	for name, tc := range map[string]struct {
		later func(h *harness) Stream
		want  int
	}{
		"a later request is being answered": {later: func(h *harness) Stream {
			s := h.r.Generate(context.Background(), Request{LLM: llm.Request{Model: "m"}, Pin: "a"})
			s.Next()
			return s
		}, want: 3},
		"no later request": {later: func(*harness) Stream { return &fakeStream{} }, want: 0},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, Config{}, accts("a", "b")...)
			var streaming Stream
			h.onAttempt = func(string) {
				h.onAttempt = nil
				h.now = h.now.Add(30 * time.Second)
				streaming = tc.later(h)
				h.on("a", noAnswer(), ok())
				h.now = h.now.Add(30 * time.Second)
			}
			h.runOK("m")
			defer streaming.Close()
			h.now = h.now.Add(2 * time.Second)
			if got := h.healthOf("a"); (got.Until == nil) != (tc.want > 0) {
				t.Errorf("health = %+v, want a rest: %v", got, tc.want == 0)
			}
			if n := h.triesOf("a", 6, time.Second); n != tc.want {
				t.Errorf("a got %d of 6 requests, want %d", n, tc.want)
			}
		})
	}
}

func TestAnAccountThatDoesNotAnswerIsTriedWhenNoOtherCan(t *testing.T) {
	t.Run("the only account", func(t *testing.T) {
		h := newHarness(t, Config{}, accts("a")...)
		h.on("a", noAnswer(), ok())
		h.run(h.req("m"))
		h.now = h.now.Add(time.Second)
		h.runOK("m")
		h.wantAttempts("a", "a")
	})
	t.Run("the pinned account", func(t *testing.T) {
		h := newHarness(t, Config{}, accts("a", "b")...)
		h.on("a", noAnswer(), ok())
		h.runOK("m")
		h.now = h.now.Add(time.Second)
		h.attempts = nil
		h.run(Request{LLM: llm.Request{Model: "m"}, Pin: "a"})
		h.wantAttempts("a")
	})
	t.Run("the others are rate limited", func(t *testing.T) {
		h := newHarness(t, Config{}, accts("a", "b")...)
		h.on("a", noAnswer(), ok())
		h.on("b", rateLimited(time.Hour))
		h.run(h.req("m"))
		h.now = h.now.Add(time.Second)
		h.attempts = nil
		h.runOK("m")
		h.wantAttempts("a")
	})
	t.Run("none answers", func(t *testing.T) {
		h := newHarness(t, Config{}, accts("a", "b")...)
		h.on("a", noAnswer(), ok())
		h.on("b", noAnswer(), ok())
		h.run(h.req("m"))
		h.now = h.now.Add(time.Second)
		h.attempts = nil
		h.runOK("m")
		h.wantAttempts("a")
	})
}

func TestAFixedTransientCooldownIsTheWholeRest(t *testing.T) {
	for ms, name := range map[int64]string{5000: "fixed", -1: "off"} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, Config{TransientErrorCooldownMS: ms}, accts("a", "b")...)
			h.on("a", noAnswer(), ok())
			h.runOK("m")
			h.now = h.now.Add(6 * time.Second)
			if n := h.triesOf("a", 6, time.Second); n != 3 {
				t.Errorf("a got %d of 6 requests, want its turns: the config says how long it is held back", n)
			}
		})
	}
}

func TestARestIsShown(t *testing.T) {
	h := newHarness(t, Config{}, accts("a", "b")...)
	h.on("a", noAnswer(), ok())
	h.runOK("m")
	h.now = h.now.Add(2 * time.Second)
	a := h.r.accounts[0]
	got := h.r.state.Health(*a, h.now, Hold{})
	if got.State != HealthOK || got.Until == nil || got.Until.Sub(h.now) != 58*time.Second || !strings.Contains(got.Why, "other accounts go first") || !strings.Contains(got.Why, "header timeout") {
		t.Errorf("health = %+v, want ok, why other accounts go first and until when", got)
	}
	order := func() (ids []string) {
		for _, s := range h.r.Plan(context.Background(), PlanRequest{Model: "m"}).Order {
			ids = append(ids, s.ID)
		}
		return ids
	}
	if got := order(); !slices.Equal(got, []string{"b", "a"}) {
		t.Errorf("plan = %v, want b before the resting a", got)
	}
	if n := h.r.state.Reset(*a, h.now); n != 1 {
		t.Errorf("a clear ended %d cooldowns, want 1", n)
	}
	if got := h.r.state.Health(*a, h.now, Hold{}); got.Until != nil {
		t.Errorf("health after a clear = %+v, want no rest", got)
	}
}

func TestAnAccountThatDidNotAnswerGoesAfterOneThatAnswered404ForARequest(t *testing.T) {
	h := newHarness(t, Config{Strategy: StrategyFillFirst}, accts("silent", "no-item", "free")...)
	fails := func(i int, s script) { h.r.state.failure(h.r.accounts[i], "m", 0, s[0].Error, h.now, 0) }
	fails(0, noAnswer())
	h.now = h.now.Add(time.Second)
	fails(1, itemMissing())
	plan := planIDs(h.r.Plan(context.Background(), PlanRequest{Model: "m"}))
	for _, a := range h.r.accounts {
		h.on(a.ID, rateLimited(time.Hour))
	}
	h.run(h.req("m"))
	h.wantAttempts("free", "no-item", "silent")
	if !slices.Equal(plan, h.attempts) {
		t.Errorf("plan = %v, the request tried %v", plan, h.attempts)
	}
}
