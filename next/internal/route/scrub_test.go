package route

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/llm"
)

const oldKey = "sk-proj-Ab3dEf6hIj9kLm2nOp5qRs8tUv1wXy4z"

func TestAnOldStateFileStopsServingAKey(t *testing.T) {
	h := newHarness(t, Config{}, accts("a", "b")...)
	at := h.now.Add(-time.Minute)
	h.r.state.Load([]SavedBlock{{Account: "a", Scope: scopeCredential, Kind: blockQuota, Until: h.now.Add(time.Hour), Source: SourceProvider,
		Error: &SavedError{Code: llm.CodeQuota, Status: 429, Message: "quota used up for key " + oldKey, At: &at}}}, h.now, nil)
	h.r.state.LoadBans([]SavedBan{{Account: "b", Class: outSignIn, Why: "Incorrect API key provided: " + oldKey, At: at, Failures: 3,
		Error: &SavedError{Code: llm.CodeAuth, Status: 401, Message: "Incorrect API key provided: " + oldKey, At: &at}}}, h.now, nil)

	ra, rb := h.r.state.Runtime(Account{ID: "a"}, h.now), h.r.state.Runtime(Account{ID: "b"}, h.now)
	saved, err := json.Marshal([]any{h.r.state.Saved(h.now), h.r.state.SavedBans()})
	if err != nil {
		t.Fatal(err)
	}
	served, err := json.Marshal([]any{ra, rb, h.healthOf("a"), h.healthOf("b")})
	if err != nil {
		t.Fatal(err)
	}
	for where, text := range map[string]string{"served": string(served), "saved again": string(saved)} {
		if strings.Contains(text, "Ab3dEf6h") {
			t.Errorf("%s still holds the key: %s", where, text)
		}
	}
	if got := h.healthOf("b").Why; got != "Incorrect API key provided: [redacted]" {
		t.Errorf("b's why = %q, want the provider's words without the key", got)
	}
	if ra.LastError == nil || ra.LastError.Message != "quota used up for key [redacted]" {
		t.Errorf("a's last error = %+v", ra.LastError)
	}
}

func TestATakeOutSaysWhyInTheProvidersWords(t *testing.T) {
	h := newHarness(t, Config{Strategy: StrategyFillFirst}, accts("a", "b")...)
	h.on("a", fail(llm.Error{Code: llm.CodeAuth, Status: 401, Retryable: true, Scope: llm.ScopeCredential, Message: "OAuth token has expired. Please sign in again."}))
	h.takeOut("m")
	got := h.healthOf("a")
	if got.Why != "OAuth token has expired. Please sign in again." || got.Failures == nil || got.Failures.Said != got.Why {
		t.Fatalf("a = %+v, want the provider's words as written", got)
	}
}
