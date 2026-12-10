package core

import (
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

func TestAGenerationNoAccountTookNamesThePausedProvider(t *testing.T) {
	var g generation
	rec := g.record(time.Now(), protocol.Generated{}, &llm.Error{Code: llm.CodeUnavailable, Status: 503, ProviderCode: "provider_paused", Paused: "pluxy/claude"})
	if rec.Provider != "pluxy/claude" || rec.Account != "" || !rec.Failed {
		t.Errorf("record provider %q account %q failed %v, want pluxy/claude, no account, failed", rec.Provider, rec.Account, rec.Failed)
	}
}
