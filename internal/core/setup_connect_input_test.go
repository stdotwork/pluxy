package core

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"

	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

type connectInputCase struct {
	Name         string            `json:"name"`
	Tool         string            `json:"tool"`
	Served       []connectModel    `json:"served"`
	Settings     json.RawMessage   `json:"settings"`
	Imported     []json.RawMessage `json:"imported"`
	CreateFolder any               `json:"create_folder"`
	Model        string            `json:"model"`
	ImportInput  json.RawMessage   `json:"import_input"`
	Input        json.RawMessage   `json:"input"`
}

func sameConnectJSON(t *testing.T, what string, got any, want json.RawMessage) {
	t.Helper()
	b, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	var g, w any
	if err := json.Unmarshal(b, &g); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(want, &w); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(g, w) {
		t.Errorf("%s:\n got %s\nwant %s", what, b, want)
	}
}

func TestConnectInputMatchesTheApp(t *testing.T) {
	raw, err := os.ReadFile("testdata/client-connect/cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Cases []connectInputCase `json:"cases"`
	}
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	if len(fixture.Cases) == 0 {
		t.Fatal("no cases")
	}
	for _, c := range fixture.Cases {
		t.Run(c.Name, func(t *testing.T) {
			switch c.Tool {
			case "codex":
				suggest := func(slugs, own []string) string { return SuggestClientModel("codex", slugs, own) }
				sameConnectJSON(t, "import input", codexImportInput(c.Served), c.ImportInput)
				settings, err := renewCodexModels(c.Settings, c.Imported)
				if err != nil {
					t.Fatal(err)
				}
				got, err := codexConnectInput(settings, c.CreateFolder, c.Served, c.Imported, c.Model, suggest)
				if err != nil {
					t.Fatal(err)
				}
				sameConnectJSON(t, "input", got, c.Input)
			case "claude-code":
				ids := make([]string, len(c.Served))
				var served []route.ServedModel
				for i, m := range c.Served {
					ids[i] = m.ID
					served = append(served, route.ServedModel{Model: protocol.Model{ID: m.ID}, Extension: m.Extension})
				}
				got, _, err := claudeCodeConnectInput(c.Settings, c.CreateFolder, ids, ownModels("claude-code", served), c.Model)
				if err != nil {
					t.Fatal(err)
				}
				sameConnectJSON(t, "input", got, c.Input)
			default:
				t.Fatalf("no tool %q", c.Tool)
			}
		})
	}
}

func TestClaudeCodePickerListsThePoolsModelsDiscoveryHides(t *testing.T) {
	served := []route.ServedModel{
		{Model: protocol.Model{ID: "claude-opus-5-5"}, Extension: "pluxy/claude"},
		{Model: protocol.Model{ID: "us.anthropic.claude-sonnet-5"}, Extension: "pluxy/fake"},
		{Model: protocol.Model{ID: "gpt-6.2-sol", DisplayName: "GPT-6.2 Sol"}, Extension: "pluxy/codex"},
		{Model: protocol.Model{ID: "grok-5"}, Extension: "pluxy/xai"},
		{Model: protocol.Model{ID: "text-embedding-4"}, Extension: "pluxy/codex"},
		{Model: protocol.Model{ID: "has space"}, Extension: "pluxy/fake"},
	}
	title := func(ext string) string { return "title of " + ext }
	got := claudeCodePicker(served, title)
	want := []map[string]any{
		{"model": "gpt-6.2-sol", "label": "GPT-6.2 Sol", "provider": "title of pluxy/codex"},
		{"model": "grok-5", "label": "grok-5", "provider": "title of pluxy/xai"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("picker rows:\n got %v\nwant %v", got, want)
	}
	if got := claudeCodePicker(served[:2], title); got == nil || len(got) != 0 {
		t.Errorf("a pool of Claude models gives %#v, want an empty list so earlier rows go", got)
	}
}
