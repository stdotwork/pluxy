package route

import (
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
)

func TestFinalErrorKeepsOneAccountsPlanHeadersOnly(t *testing.T) {
	refused := llm.Error{Code: llm.CodeRateLimit, Status: 429, Scope: llm.ScopeModel, Retryable: true, Message: "limited",
		Headers: map[string]string{
			"anthropic-ratelimit-unified-status": "rejected", "anthropic-ratelimit-unified-reset": "1794646800",
			"anthropic-ratelimit-requests-remaining": "0",
		}}
	h := newHarness(t, Config{}, accts("a")...)
	h.on("a", fail(refused))
	got := lastError(t, h.run(h.req("m"))).Headers
	if got["anthropic-ratelimit-unified-status"] != "rejected" || got["anthropic-ratelimit-requests-remaining"] != "0" {
		t.Errorf("one account's refusal lost its headers: %v", got)
	}

	h = newHarness(t, Config{}, accts("a", "b")...)
	h.on("a", fail(refused))
	h.on("b", fail(refused))
	got = lastError(t, h.run(h.req("m"))).Headers
	if len(got) != 1 || got["anthropic-ratelimit-requests-remaining"] != "0" {
		t.Errorf("a refusal across two accounts carries headers %v, want only the per-minute one", got)
	}
}
