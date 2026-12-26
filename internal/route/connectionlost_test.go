package route

import (
	"testing"

	"github.com/stdotwork/pluxy/sdk/llm"
)

func TestARequestThatMayHaveRunGoesToNoOtherModelOfItsPool(t *testing.T) {
	lost := fail(llm.Error{Code: llm.CodeUnavailable, Scope: llm.ScopeEndpoint, ProviderCode: llm.ProviderConnectionLost})
	pool := Account{ID: "a", Models: []ModelEntry{{Name: "m-1", Alias: "m"}, {Name: "m-2", Alias: "m"}}}
	h := newHarness(t, Config{}, pool)
	h.on("a", lost, ok())
	if evs := h.run(h.req("m")); evs[0].Error == nil || evs[0].Error.ProviderCode != llm.ProviderConnectionLost {
		t.Errorf("got %+v, want the lost connection", evs[0])
	}
	h.wantAttempts("a")

	h = newHarness(t, Config{}, pool)
	h.on("a", lost, ok())
	req := h.req("m")
	req.ReadOnly = true
	h.run(req)
	h.wantAttempts("a", "a")
}
