package core

import (
	"encoding/json"
	"fmt"
	"slices"
	"testing"

	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

func TestConnectingCodexSendsTheAccountsOwnEntriesInTheirOrder(t *testing.T) {
	entries := map[string]json.RawMessage{
		"codex-auto-review": json.RawMessage(`{"slug":"codex-auto-review","priority":43,"visibility":"hide"}`),
		"gpt-6.1-sol":       json.RawMessage(`{"slug":"gpt-6.1-sol","priority":5,"multi_agent_version":"v2"}`),
		"gpt-6.3-astra":     json.RawMessage(`{"slug":"gpt-6.3-astra","priority":1,"display_name":"GPT-6.3-Astra"}`),
	}
	var served []route.ServedModel
	add := func(ext, id, upstream, name string) {
		served = append(served, route.ServedModel{Extension: ext, Upstream: upstream, Model: protocol.Model{ID: id, DisplayName: name}})
	}
	add("pluxy/claude", "claude-opus-5-5", "", "")
	add(codexExtension, "codex-auto-review", "", "")
	add(codexExtension, "gpt-6.1-sol", "", "")
	add(codexExtension, "gpt-new", "", "")
	add(codexExtension, "team-astra", "gpt-6.3-astra", "Team Astra")
	for i := range maxToolModels {
		add("pluxy/openai-compatible", fmt.Sprintf("other-%d", i), "", "")
	}

	models := codexConnectModels(served, entries)
	var ids []string
	for _, m := range models {
		ids = append(ids, m.ID)
	}
	if want := []string{"team-astra", "gpt-6.1-sol", "codex-auto-review", "gpt-new", "claude-opus-5-5", "other-0"}; !slices.Equal(ids[:len(want)], want) || len(ids) != maxToolModels {
		t.Fatalf("%d models, starting %q, want %d starting %q", len(ids), ids[:len(want)], maxToolModels, want)
	}

	list := codexImportInput(models)["models"].([]map[string]any)
	withCodexEntries(list, entries)
	entry, _ := list[0]["entry"].(map[string]any)
	if entry["display_name"] != "Team Astra" || entry["priority"] != 1.0 {
		t.Errorf("entry of the renamed model = %v", entry)
	}
	if entry, _ := list[1]["entry"].(map[string]any); entry["multi_agent_version"] != "v2" {
		t.Errorf("entry of gpt-6.1-sol = %v", entry)
	}
	for _, i := range []int{3, 4} {
		if list[i]["entry"] != nil {
			t.Errorf("%v has the entry %v", list[i]["slug"], list[i]["entry"])
		}
	}
}

func TestCodexStartsWithTheFirstModelItWouldShow(t *testing.T) {
	imported := []json.RawMessage{
		json.RawMessage(`{"slug":"codex-auto-review","visible":false}`),
		json.RawMessage(`{"slug":"claude-opus-5-5","visible":true}`),
		json.RawMessage(`{"slug":"gpt-6.3-astra","visible":true}`),
		json.RawMessage(`{"slug":"gpt-6.1-sol","visible":true}`),
	}
	if got := firstListedCodexModel(imported, []string{"codex-auto-review", "gpt-6.1-sol", "gpt-6.3-astra"}); got != "gpt-6.3-astra" {
		t.Errorf("starts with %q", got)
	}
}

func TestConnectingCodexAgainRenewsItsModelsAndKeepsEdits(t *testing.T) {
	imported := []json.RawMessage{
		json.RawMessage(`{"slug":"new","context_window":1}`),
		json.RawMessage(`{"slug":"plain","context_window":272000,"max_context_window":272000,"visible":true}`),
		json.RawMessage(`{"slug":"edited","context_window":272000,"max_context_window":272000,"visible":true}`),
		json.RawMessage(`{"slug":"unmarked","context_window":272000,"max_context_window":272000,"visible":true}`),
	}
	settings := json.RawMessage(`{"state":"configured","models":[
		{"slug":"gone","context_window":5},
		{"slug":"plain","context_window":500000,"max_context_window":872000,"visible":false,"edited":[]},
		{"slug":"edited","context_window":500000,"max_context_window":872000,"visible":false,"edited":["context_window"]},
		{"slug":"unmarked","context_window":500000,"max_context_window":872000,"visible":false}]}`)
	got, err := renewCodexModels(settings, imported)
	if err != nil {
		t.Fatal(err)
	}
	sameConnectJSON(t, "settings", got, json.RawMessage(`{"state":"configured","models":[
		{"slug":"new","context_window":1},
		{"slug":"plain","context_window":272000,"max_context_window":272000,"visible":true},
		{"slug":"edited","context_window":500000,"max_context_window":872000,"visible":true},
		{"slug":"unmarked","context_window":500000,"max_context_window":872000,"visible":false},
		{"slug":"gone","context_window":5}]}`))
}

func TestANameThePersonGaveACodexModelIsNotTakenForItsOwn(t *testing.T) {
	asked := []map[string]any{{"slug": "gpt-6.1-sol", "entry": map[string]any{"display_name": "GPT-6.1 Sol"}}}
	models := []map[string]any{{"slug": "gpt-6.1-sol", "display_name": "My Sol"}, {"slug": "claude-opus-5-5"}}
	withEntriesOf(models, asked)
	entry, _ := models[0]["entry"].(map[string]any)
	if entry["display_name"] != "GPT-6.1 Sol" || models[0]["display_name"] != "My Sol" || models[1]["entry"] != nil {
		t.Errorf("models = %v", models)
	}
}
