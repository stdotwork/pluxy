package anthropicmessages

import (
	"bytes"
	"testing"

	"github.com/stdotwork/pluxy/internal/jsonscan"
)

func FuzzABodyWithoutTopLevelContextManagementHasNoEdits(f *testing.F) {
	edits := `{"edits":[{"type":"clear_tool_uses_20250919"}]}`
	for _, s := range []string{
		`{"context_management":` + edits + `}`,
		`{"Context_Management":` + edits + `,"x":"\"context_management\"","y":{"context_management":1}}`,
		`{"context\u005fmanagement":` + edits + `,"y":{"context_management":1}}`,
		`{"context_management":null,"context_management":` + edits + `}`,
		`{"context_management":` + edits + `,"context_management":null}`,
		`{"messages":[{"context_management":` + edits + `}]}`,
		`{"messages":"\\\"context_management\\\"","context_management":` + edits,
		`[{"context_management":` + edits + `}]`,
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, body []byte) {
		if !jsonscan.MayHaveMember(body, "context_management") && len(clearToolUseSpecs(body)) > 0 {
			t.Fatalf("%q: its edits would be skipped", body)
		}
		before := bytes.Clone(body)
		edited, _, changed := contextEditPlan(body)
		if !bytes.Equal(body, before) || !changed && !bytes.Equal(edited, body) {
			t.Fatalf("%q: became %q, changed %v", before, edited, changed)
		}
	})
}

func BenchmarkContextEditPlanWithoutEdits(b *testing.B) {
	body := agentMessagesBody(256, 30)
	b.SetBytes(int64(len(body)))
	for b.Loop() {
		contextEditPlan(body)
	}
}
