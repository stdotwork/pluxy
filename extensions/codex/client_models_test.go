package main

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/extensions/codex/codextest"
)

type catalogModel struct {
	name, upstream, display string
	nonCodex                bool
	entry                   map[string]any
}

func catalogForTest(t *testing.T, version string, models ...catalogModel) []map[string]any {
	t.Helper()
	wire := make([]map[string]any, 0, len(models))
	for _, m := range models {
		w := map[string]any{"name": m.name, "upstream": m.upstream, "entry": m.entry}
		if m.display != "" {
			w["display_name"] = m.display
		}
		if m.nonCodex {
			w["non_codex"] = true
		}
		wire = append(wire, w)
	}
	b, _ := json.Marshal(map[string]any{"client_version": version, "models": wire})
	raw, err := buildClientModels(b)
	if err != nil {
		t.Fatal(err)
	}
	var got struct{ Models []map[string]any }
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	return got.Models
}

func entryWithLevels(slug string, priority int, efforts ...string) map[string]any {
	e := codextest.CatalogEntry(slug, priority)
	levels := make([]any, 0, len(efforts))
	for _, effort := range efforts {
		levels = append(levels, map[string]any{"effort": effort, "description": effort})
	}
	e["supported_reasoning_levels"] = levels
	return e
}

func TestClientModelsComeFromTheAccountsEntries(t *testing.T) {
	entry := entryWithLevels("gpt-fake", 1, "low", "medium", "high", "max", "ultra")
	entry["unknown_future_field"] = map[string]any{"kept": true}
	for _, tc := range []struct {
		version string
		levels  int
	}{
		{"v0.143", 3}, {"0.143.0-beta", 3}, {"0.143.x", 5}, {"", 5}, {"malformed", 5},
	} {
		t.Run(tc.version, func(t *testing.T) {
			got := catalogForTest(t, tc.version, catalogModel{name: "public", upstream: "gpt-fake", display: "Coding", entry: entry})
			if len(got) != 1 {
				t.Fatalf("models = %d", len(got))
			}
			m := got[0]
			if m["slug"] != "public" || m["display_name"] != "Coding" || len(m["supported_reasoning_levels"].([]any)) != tc.levels {
				t.Fatalf("slug=%v display=%v levels=%v", m["slug"], m["display_name"], m["supported_reasoning_levels"])
			}
			if m["base_instructions"] != entry["base_instructions"] || m["minimal_client_version"] != "0.100.0" || !reflect.DeepEqual(m["unknown_future_field"], entry["unknown_future_field"]) {
				t.Fatalf("the account's entry was not kept whole: %v", m)
			}
		})
	}
}

func TestClientModelsPriorityOrderAndModelsWithoutAnEntry(t *testing.T) {
	got := catalogForTest(t, "",
		catalogModel{name: "luna", upstream: "l", entry: codextest.CatalogEntry("l", 30)},
		catalogModel{name: "none", upstream: "n"},
		catalogModel{name: "from-template", upstream: "gpt-6.1-sol"},
		catalogModel{name: "sol", upstream: "s", entry: codextest.CatalogEntry("s", 10)},
		catalogModel{name: "astra", upstream: "a", entry: codextest.CatalogEntry("a", 20)},
	)
	var names []any
	for _, m := range got {
		names = append(names, m["slug"])
	}
	if !reflect.DeepEqual(names, []any{"from-template", "sol", "astra", "luna"}) {
		t.Fatalf("order = %v, want priority order: a model with no entry from the hand copy, none for a model in neither", names)
	}
}

func TestClientModelsSharedProvider(t *testing.T) {
	entry := codextest.CatalogEntry("gpt-fake", 1)
	entry["prefer_websockets"], entry["supports_search_tool"] = true, true
	got := catalogForTest(t, "", catalogModel{name: "shared", upstream: "gpt-fake", nonCodex: true, entry: entry})[0]
	want := map[string]any{"prefer_websockets": false, "service_tiers": []any{}, "apply_patch_tool_type": "freeform", "tool_mode": "direct", "use_responses_lite": false, "supports_reasoning_effort_updates": false, "upgrade": nil, "availability_nux": nil, "supports_search_tool": false}
	for k, v := range want {
		if !reflect.DeepEqual(got[k], v) {
			t.Errorf("shared %s = %v, want %v", k, got[k], v)
		}
	}
	pure := catalogForTest(t, "", catalogModel{name: "pure", upstream: "gpt-fake", entry: entry})[0]
	if pure["prefer_websockets"] != true || pure["supports_search_tool"] != true || pure["apply_patch_tool_type"] != "freeform" {
		t.Fatalf("shared reply changed a pure model: %v", pure)
	}
}

func TestClientModelTemplates(t *testing.T) {
	var payload struct{ Models []map[string]json.RawMessage }
	if err := json.Unmarshal(clientModelsJSON, &payload); err != nil {
		t.Fatal(err)
	}
	templates := clientTemplates()
	if len(payload.Models) != len(templates) {
		t.Fatalf("%d templates for %d models", len(templates), len(payload.Models))
	}
	for _, slug := range []string{"gpt-6.3-astra", "gpt-6.2-sol", "gpt-6.1-sol", "gpt-5.5"} {
		var m struct {
			DisplayName string `json:"display_name"`
			Messages    struct {
				Instructions string `json:"instructions_template"`
			} `json:"model_messages"`
		}
		raw, _ := json.Marshal(templates[slug])
		if err := json.Unmarshal(raw, &m); err != nil || !strings.EqualFold(m.DisplayName, slug) || m.Messages.Instructions == "" {
			t.Errorf("%s: %q with %d characters of instructions: %v", slug, m.DisplayName, len(m.Messages.Instructions), err)
		}
	}
}

func TestClientModelsUpgradeNamesAPublicModel(t *testing.T) {
	old := codextest.CatalogEntry("gpt-old", 1)
	old["upgrade"] = map[string]any{"model": "gpt-new", "migration_markdown": "moved"}
	gone := codextest.CatalogEntry("gpt-gone", 2)
	gone["upgrade"] = map[string]any{"model": "gpt-not-served"}
	got := catalogForTest(t, "",
		catalogModel{name: "team/old", upstream: "gpt-old", entry: old},
		catalogModel{name: "team/gone", upstream: "gpt-gone", entry: gone},
		catalogModel{name: "team/new", upstream: "gpt-new", entry: codextest.CatalogEntry("gpt-new", 3)},
	)
	want := map[string]any{"team/old": map[string]any{"model": "team/new", "migration_markdown": "moved"}, "team/gone": nil, "team/new": nil}
	for _, m := range got {
		if !reflect.DeepEqual(m["upgrade"], want[m["slug"].(string)]) {
			t.Errorf("%v upgrade = %v, want %v", m["slug"], m["upgrade"], want[m["slug"].(string)])
		}
	}
}

func TestOlderCodexGetsBaseInstructionsForEveryShippedModel(t *testing.T) {
	for slug := range clientTemplates() {
		got := catalogForTest(t, "0.140.0", catalogModel{name: slug, upstream: slug})[0]
		if text, _ := got["base_instructions"].(string); text == "" {
			t.Errorf("%s has no base_instructions", slug)
		}
	}
}
