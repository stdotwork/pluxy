package route

import (
	"testing"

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
