package route

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/sdk/llm"
)

func TestARequestNoAccountPaysForAnswersWithTheRefusal(t *testing.T) {
	const words = "Extra usage is required for long context requests."
	h := newHarness(t, Config{Strategy: StrategyFillFirst}, accts("a", "b")...)
	for _, id := range []string{"a", "b"} {
		h.on(id, fail(llm.Error{Code: llm.CodeUnsupported, Status: 429, Retryable: true, Scope: llm.ScopeCredential, Message: words}))
	}
	for _, endpoint := range []bool{false, true} {
		req := h.req("m")
		req.Endpoint = endpoint
		if e := lastError(t, h.run(req)); e.Status != 429 || e.Message != words {
			t.Errorf("endpoint %v: reply %d %q, want the provider's 429 and words", endpoint, e.Status, e.Message)
		}
	}
	h.wantAttempts("a", "b", "a", "b")
	h.on("a", ok())
	h.runOK("m")
	h.wantAttempts("a", "b", "a", "b", "a")
}

func TestExtraRoundsDoNotRepeatARequestNoAccountTakes(t *testing.T) {
	declined := fail(llm.Error{Code: llm.CodeUnsupported, Status: 429, Retryable: true, Scope: llm.ScopeCredential, Message: "Extra usage is required for long context requests."})

	h := newHarness(t, Config{Strategy: StrategyFillFirst, RequestRetry: rounds(3)}, accts("a", "b")...)
	h.on("a", declined)
	h.on("b", declined)
	if e := lastError(t, h.run(h.req("m"))); e.Code != llm.CodeUnsupported {
		t.Errorf("reply %+v, want the refusal", e)
	}
	h.wantAttempts("a", "b")

	h = newHarness(t, Config{Strategy: StrategyFillFirst, MaxWaitMS: 60_000}, Account{ID: "a", RequestRetry: rounds(1)}, Account{ID: "b"})
	h.on("a", rateLimited(time.Second), ok())
	h.on("b", declined)
	h.runOK("m")
	h.wantAttempts("a", "b", "a")
}

func TestARefusedModelIsWaitedForWithinMaxWait(t *testing.T) {
	const words = "Your organization must be verified to use the model."
	refused := fail(llm.Error{Code: llm.CodePermission, Status: 403, Retryable: true, Scope: llm.ScopeModel, Message: words})
	for name, cfg := range map[string]Config{"max_wait_ms": {MaxWaitMS: 60_000}, "with request_retry": {MaxWaitMS: 60_000, RequestRetry: rounds(1)}} {
		h := newHarness(t, cfg, accts("a")...)
		h.on("a", refused, ok())
		h.run(h.req("m"))
		h.now = h.now.Add(20 * time.Minute)
		if e := lastError(t, h.run(h.req("m"))); e.Status != 403 || !strings.HasPrefix(e.Message, words) {
			t.Errorf("%s: 10 minutes before pluxy asks again: reply %d %q, want the refusal", name, e.Status, e.Message)
		}
		h.now = h.now.Add(9*time.Minute + 55*time.Second)
		h.runOK("m")
		if !slices.Equal(h.slept, []time.Duration{5 * time.Second}) {
			t.Errorf("%s: slept %v, want the 5 seconds left", name, h.slept)
		}
		h.wantAttempts("a", "a")
	}
}

func TestAModelRefusedOnEveryAccountAnswersWithTheRefusal(t *testing.T) {
	const words = "The 'm' model is not supported when using Codex with a ChatGPT account."
	refused := fail(llm.Error{Code: llm.CodePermission, Status: 400, Retryable: true, Scope: llm.ScopeModel, Message: words})
	limited := fail(llm.Error{Code: llm.CodeRateLimit, Status: 429, Retryable: true, Scope: llm.ScopeModel, RetryAfterMS: time.Hour.Milliseconds()})
	missing := modelMissing("m")
	for _, c := range []struct {
		name    string
		b       script
		status  int
		message string
	}{
		{"every account", refused, 400, words + " (pluxy asks the provider again in 29m0s)"},
		{"one refused, one without it", missing, 400, words + " (pluxy asks the provider again in 29m0s)"},
		{"one refused, one resting", limited, 429, `every account for model "m" is cooling down; try again in 29m0s`},
	} {
		h := newHarness(t, Config{Strategy: StrategyFillFirst}, accts("a", "b")...)
		h.on("a", refused)
		h.on("b", c.b)
		h.run(h.req("m"))
		h.wantAttempts("a", "b")
		h.now = h.now.Add(time.Minute)
		if e := lastError(t, h.run(h.req("m"))); e.Status != c.status || !strings.HasPrefix(e.Message, c.message) {
			t.Errorf("%s: reply %d %q, want %d %q", c.name, e.Status, e.Message, c.status, c.message)
		}
		h.wantAttempts("a", "b")
		h.on("a", ok())
		h.runOK("other")
		h.now = h.now.Add(29 * time.Minute)
		h.runOK("m")
		h.wantAttempts("a", "b", "a", "a")
	}
}

func TestAModelRefusedOnAnAccountLeavesItServingItsOtherModels(t *testing.T) {
	const words = "Your organization must be verified to use the model."
	h := newHarness(t, Config{}, accts("a")...)
	h.on("a", fail(llm.Error{Code: llm.CodePermission, Status: 403, Retryable: true, Scope: llm.ScopeModel, Message: words}), ok())
	h.run(h.req("m"))
	h.runOK("other")
	got := h.healthOf("a")
	if got.State != HealthOK || got.Model != "m" || got.Why != "model m: "+words || got.Until == nil || got.Until.Sub(h.now) != 30*time.Minute {
		t.Errorf("health = %+v, want ok, naming model m and when pluxy asks again", got)
	}
}

func TestAModelNoAccountHasAnswersWithTheProvidersWords(t *testing.T) {
	h := newHarness(t, Config{}, accts("a")...)
	h.on("a", modelMissing("m"))
	h.run(h.req("m"))
	h.now = h.now.Add(time.Hour)
	if e := lastError(t, h.run(h.req("m"))); e.Code != llm.CodeNotFound || e.Status != 404 || e.Message != "no such model: m (pluxy asks the provider again in 11h0m0s)" {
		t.Errorf("reply %d %s %q, want the provider's 404 and when pluxy asks again", e.Status, e.Code, e.Message)
	}
	h.wantAttempts("a")
}
