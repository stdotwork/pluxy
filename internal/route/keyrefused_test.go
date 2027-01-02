package route

import (
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/sdk/llm"
)

func TestRefusedAccountKeyIsNotBlamedOnTheTool(t *testing.T) {
	h := newHarness(t, Config{}, accts("mine")...)
	h.on("mine", fail(llm.Error{Code: llm.CodeAuth, Scope: llm.ScopeCredential, Status: 401, Retryable: true, Message: "invalid x-api-key"}))
	e := lastError(t, h.run(h.req("m")))
	if e.Code != llm.CodeAuth || e.Status != 503 || e.ProviderCode != AccountSignedOut || strings.Contains(e.Message, "mine") ||
		!strings.Contains(e.Message, h.r.state.PublicID("mine")) || !strings.Contains(e.Message, "your tool's own key is fine") || !strings.Contains(e.Message, "invalid x-api-key") {
		t.Errorf("got %s %d %s: %q", e.Code, e.Status, e.ProviderCode, e.Message)
	}
}

func TestSpentCreditIsNotACooldown(t *testing.T) {
	spent := &llm.Error{Code: llm.CodeQuota, Scope: llm.ScopeCredential, Status: 429, Message: "Your prepayment credits are depleted."}
	if e := coolingError("m", 0, spent, false); !strings.Contains(e.Message, "run out of credit") || !strings.Contains(e.Message, "depleted") {
		t.Errorf("message = %q", e.Message)
	}
	window := *spent
	window.RetryAfterMS = 60_000
	if e := coolingError("m", 0, &window, false); strings.Contains(e.Message, "credit") {
		t.Errorf("message = %q", e.Message)
	}
}
