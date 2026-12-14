package core

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/route"
	"github.com/stdotwork/pluxy/next/protocol"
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
				got, err := codexConnectInput(c.Settings, c.CreateFolder, c.Served, c.Imported, c.Model, suggest)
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
