package host

import (
	"slices"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

func TestCitationsMinorGating(t *testing.T) {
	if CitationsMinor != 31 {
		t.Fatalf("CitationsMinor = %d, want 31", CitationsMinor)
	}
	if protocol.Minor < CitationsMinor {
		t.Fatalf("protocol.Minor = %d, want >= %d", protocol.Minor, CitationsMinor)
	}
	start, end := 0, 4
	itemEnd := llm.Event{
		Type:      llm.EventItemEnd,
		Index:     0,
		Citations: []llm.Citation{{URL: "https://example.com", Title: "Example", StartIndex: &start, EndIndex: &end}},
	}
	fin := llm.Event{
		Type:    llm.EventFinish,
		Finish:  &llm.Finish{Reason: llm.FinishStop},
		Sources: []llm.Source{{URL: "https://example.com", Title: "Example"}},
	}

	oldExt := &Extension{info: protocol.Info{ProtocolMinor: CitationsMinor - 1}}
	gotEnd := oldExt.normalizeEvent(itemEnd)
	if gotEnd.Citations != nil {
		t.Errorf("minor %d kept Citations: %+v, want nil", CitationsMinor-1, gotEnd.Citations)
	}
	gotFin := oldExt.normalizeEvent(fin)
	if gotFin.Sources != nil {
		t.Errorf("minor %d kept Sources: %+v, want nil", CitationsMinor-1, gotFin.Sources)
	}

	newExt := &Extension{info: protocol.Info{ProtocolMinor: CitationsMinor}}
	gotEnd = newExt.normalizeEvent(itemEnd)
	if len(gotEnd.Citations) != 1 || gotEnd.Citations[0].URL != "https://example.com" {
		t.Errorf("minor %d Citations = %+v, want preserved", CitationsMinor, gotEnd.Citations)
	}
	gotFin = newExt.normalizeEvent(fin)
	if len(gotFin.Sources) != 1 || gotFin.Sources[0].URL != "https://example.com" {
		t.Errorf("minor %d Sources = %+v, want preserved", CitationsMinor, gotFin.Sources)
	}
}

func TestSearchQueriesMinorGating(t *testing.T) {
	if SearchQueriesMinor != 48 || protocol.Minor < SearchQueriesMinor {
		t.Fatalf("SearchQueriesMinor = %d and protocol.Minor = %d, want 48 and at least that", SearchQueriesMinor, protocol.Minor)
	}
	fin := llm.Event{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop}, SearchQueries: []string{"oslo weather"}}

	old := &Extension{info: protocol.Info{ProtocolMinor: 47}}
	if got := old.normalizeEvent(fin).SearchQueries; got != nil {
		t.Errorf("minor 47 kept search queries %q", got)
	}
	current := &Extension{info: protocol.Info{ProtocolMinor: 48}}
	if got := current.normalizeEvent(fin).SearchQueries; !slices.Equal(got, []string{"oslo weather"}) {
		t.Errorf("minor 48 search queries = %q, want them kept", got)
	}
}

func TestCacheWrite1hMinorGating(t *testing.T) {
	if CacheWrite1hMinor != 62 || protocol.Minor < CacheWrite1hMinor {
		t.Fatalf("CacheWrite1hMinor = %d and protocol.Minor = %d, want 62 and at least that", CacheWrite1hMinor, protocol.Minor)
	}
	usage := &llm.Usage{InputTokens: llm.Int64(10), CacheWriteInputTokens: llm.Int64(4), CacheWrite1hInputTokens: llm.Int64(3)}
	fin := llm.Event{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop}, Usage: usage}
	failed := llm.Event{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeUpstream, Usage: usage}}

	old := &Extension{info: protocol.Info{ProtocolMinor: 61}}
	if got := old.normalizeEvent(fin).Usage; got.CacheWrite1hInputTokens != nil || got.CacheWriteInputTokens == nil {
		t.Errorf("minor 61 usage = %+v, want the one-hour count dropped and the writes kept", got)
	}
	if got := old.normalizeEvent(failed).Error.Usage; got.CacheWrite1hInputTokens != nil {
		t.Errorf("minor 61 error usage = %+v, want the one-hour count dropped", got)
	}
	if usage.CacheWrite1hInputTokens == nil {
		t.Error("the extension's own usage was changed")
	}
	current := &Extension{info: protocol.Info{ProtocolMinor: 62}}
	if got := current.normalizeEvent(fin).Usage; got.CacheWrite1hInputTokens == nil || *got.CacheWrite1hInputTokens != 3 {
		t.Errorf("minor 62 usage = %+v, want the one-hour count kept", got)
	}
}

func TestReportedCostMinorGating(t *testing.T) {
	if ReportedCostMinor != 64 || protocol.Minor < ReportedCostMinor {
		t.Fatalf("ReportedCostMinor = %d and protocol.Minor = %d, want 64 and at least that", ReportedCostMinor, protocol.Minor)
	}
	cost := 0.25
	tokens := int64(7)
	fin := llm.Event{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop}, Usage: &llm.Usage{InputTokens: &tokens, CostUSD: &cost}}
	failed := llm.Event{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeUpstream, Usage: &llm.Usage{InputTokens: &tokens, CostUSD: &cost}}}

	old := &Extension{info: protocol.Info{ProtocolMinor: ReportedCostMinor - 1}}
	if got := old.normalizeEvent(fin).Usage; got == nil || got.CostUSD != nil || got.InputTokens == nil || *got.InputTokens != 7 {
		t.Errorf("minor %d finish usage = %+v, want the tokens and no cost", ReportedCostMinor-1, got)
	}
	if got := old.normalizeEvent(failed).Error.Usage; got == nil || got.CostUSD != nil || got.InputTokens == nil {
		t.Errorf("minor %d error usage = %+v, want the tokens and no cost", ReportedCostMinor-1, got)
	}
	if fin.Usage.CostUSD == nil || failed.Error.Usage.CostUSD == nil {
		t.Error("normalising changed the caller's event")
	}

	current := &Extension{info: protocol.Info{ProtocolMinor: ReportedCostMinor}}
	if got := current.normalizeEvent(fin).Usage; got == nil || got.CostUSD == nil || *got.CostUSD != 0.25 {
		t.Errorf("minor %d finish usage = %+v, want the cost kept", ReportedCostMinor, got)
	}
	if got := current.normalizeEvent(failed).Error.Usage; got == nil || got.CostUSD == nil {
		t.Errorf("minor %d error usage = %+v, want the cost kept", ReportedCostMinor, got)
	}
}

func TestReasoningFieldMinorGating(t *testing.T) {
	if ReasoningFieldMinor != 65 || protocol.Minor < ReasoningFieldMinor {
		t.Fatalf("ReasoningFieldMinor = %d and protocol.Minor = %d, want 65 and at least that", ReasoningFieldMinor, protocol.Minor)
	}
	start := llm.Event{Type: llm.EventItemStart, Item: &llm.ItemStart{Kind: llm.ItemReasoning, ReasoningField: llm.ReasoningFieldReasoning}}

	old := &Extension{info: protocol.Info{ProtocolMinor: ReasoningFieldMinor - 1}}
	if got := old.normalizeEvent(start).Item; got.Kind != llm.ItemReasoning || got.ReasoningField != "" {
		t.Errorf("minor %d item = %+v, want the kind and no reasoning field", ReasoningFieldMinor-1, got)
	}
	if start.Item.ReasoningField == "" {
		t.Error("normalising changed the caller's event")
	}

	current := &Extension{info: protocol.Info{ProtocolMinor: ReasoningFieldMinor}}
	if got := current.normalizeEvent(start).Item; got.ReasoningField != llm.ReasoningFieldReasoning {
		t.Errorf("minor %d item = %+v, want the reasoning field kept", ReasoningFieldMinor, got)
	}
}
