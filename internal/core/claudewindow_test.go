package core

import (
	"testing"

	"github.com/stdotwork/pluxy/internal/route"
)

func TestClaudeCodeStartsWithTheWindowItsModelsHave(t *testing.T) {
	var served []route.ServedModel
	for id, length := range map[string]int{"claude-opus-5-5": 1_000_000, "gpt-6": 272_000, "tiny": 32_000, "gemini-9": 2_000_000, "unlisted": 0} {
		m := route.ServedModel{}
		m.ID, m.ContextLength = id, length
		served = append(served, m)
	}
	for name, c := range map[string]struct {
		opus, haiku string
		want        int
	}{
		"Claude's own models":              {"claude-opus-5-5[1m]", "claude-haiku-5-5", 1_000_000},
		"a model of unknown length":        {"claude-opus-5-5", "unlisted", claudeWindowDefault},
		"another provider's shorter model": {"claude-opus-5-5", "gpt-6", 272_000},
		"a longer model than it takes":     {"gemini-9", "gemini-9", 1_000_000},
		"a very short side model":          {"claude-opus-5-5", "tiny", claudeWindowDefault},
	} {
		if got := claudeCodeWindow(map[string]any{"opus": c.opus, "haiku": c.haiku}, served); got != c.want {
			t.Errorf("%s: %d, want %d", name, got, c.want)
		}
	}
}
