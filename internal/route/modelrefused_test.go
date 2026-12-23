package route

import (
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

func TestAModelRefusedOnEveryAccountAnswersWithTheRefusal(t *testing.T) {
	const words = "The 'm' model is not supported when using Codex with a ChatGPT account."
	refused := fail(llm.Error{Code: llm.CodePermission, Status: 400, Retryable: true, Scope: llm.ScopeModel, Message: words})
	limited := fail(llm.Error{Code: llm.CodeRateLimit, Status: 429, Retryable: true, Scope: llm.ScopeModel, RetryAfterMS: time.Hour.Milliseconds()})
	for _, c := range []struct {
		name    string
		b       script
		status  int
		message string
	}{
		{"every account", refused, 400, words + " (pluxy asks the provider again in 29m0s)"},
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
