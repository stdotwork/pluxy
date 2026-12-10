package protocol_test

import (
	"slices"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

func TestRedactorEventSearchQueries(t *testing.T) {
	secret := "sk-super-secret-token-1234567890"
	r := protocol.NewRedactor(&protocol.Credential{Kind: "api_key", APIKey: secret})
	fin := llm.Event{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop}, SearchQueries: []string{"who owns " + secret}}

	got := r.Event(fin)
	if want := []string{"who owns " + protocol.Redacted}; !slices.Equal(got.SearchQueries, want) {
		t.Errorf("search queries = %q, want %q", got.SearchQueries, want)
	}
	if fin.SearchQueries[0] != "who owns "+secret {
		t.Error("redacting changed the caller's list")
	}
}
