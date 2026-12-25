package server

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

func servedModel(id, extension string, mutate func(*route.ServedModel)) route.ServedModel {
	m := route.ServedModel{Model: protocol.Model{ID: id}, Extension: extension}
	if mutate != nil {
		mutate(&m)
	}
	return m
}

func decodeCatalog(t *testing.T, body []byte) []map[string]any {
	t.Helper()
	var got struct{ Models []map[string]any }
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatalf("catalog %s: %v", body, err)
	}
	return got.Models
}

func TestCodexCatalogEntryOfAnotherProvidersModel(t *testing.T) {
	served := []route.ServedModel{servedModel("claude-opus-5-5", "pluxy/claude", func(m *route.ServedModel) {
		m.DisplayName, m.ContextLength = "Claude Opus 5.5", 500000
		m.InputModalities = []string{"TEXT", "IMAGE"}
		m.Capabilities = &protocol.ModelCapabilities{Reasoning: true, ReasoningLevels: []string{"high", "low", "max", "bogus", "medium"}}
	})}
	models := decodeCatalog(t, mergeCodexCatalog(nil, served, "0.174.0"))
	if len(models) != 1 {
		t.Fatalf("models = %v", models)
	}
	m := models[0]
	levels, _ := m["supported_reasoning_levels"].([]any)
	var efforts []string
	for _, l := range levels {
		efforts = append(efforts, l.(map[string]any)["effort"].(string))
	}
	modalities, _ := m["input_modalities"].([]any)
	if m["slug"] != "claude-opus-5-5" || m["display_name"] != "Claude Opus 5.5" || m["context_window"] != float64(500000) ||
		m["default_reasoning_level"] != "medium" || !slices.Equal(efforts, []string{"low", "medium", "high", "max"}) || len(modalities) != 2 ||
		m["visibility"] != "list" || m["tool_mode"] != "direct" || m["base_instructions"] == "" || m["apply_patch_tool_type"] != "freeform" {
		t.Errorf("entry = %v", m)
	}
	for _, field := range []string{"slug", "display_name", "supported_reasoning_levels", "shell_type", "visibility", "supported_in_api", "priority",
		"base_instructions", "truncation_policy", "support_verbosity", "experimental_supported_tools"} {
		if _, ok := m[field]; !ok {
			t.Errorf("entry has no %s, which Codex requires", field)
		}
	}
	older := decodeCatalog(t, mergeCodexCatalog(nil, served, "0.143.0"))
	levels, _ = older[0]["supported_reasoning_levels"].([]any)
	if len(levels) != 3 {
		t.Errorf("a client older than 0.144 got levels %v, want low, medium and high", levels)
	}
}

func TestCodexCatalogEntryWithoutMetadata(t *testing.T) {
	models := decodeCatalog(t, mergeCodexCatalog(nil, []route.ServedModel{servedModel("grok-4", "pluxy/xai", nil)}, ""))
	m := models[0]
	levels, _ := m["supported_reasoning_levels"].([]any)
	if m["context_window"] != float64(defaultMaxInputTokens) || m["display_name"] != "grok-4" || len(levels) != 0 {
		t.Errorf("entry = %v", m)
	}
	if _, ok := m["default_reasoning_level"]; ok {
		t.Errorf("a model with no reasoning levels got default_reasoning_level %v", m["default_reasoning_level"])
	}
}

func TestCatalogSaysHowLongAnAnswerMayBe(t *testing.T) {
	limit := func(n int) func(*route.ServedModel) {
		return func(m *route.ServedModel) { m.MaxOutputTokens = n }
	}
	own, _ := parseCatalogEntries([]byte(`{"models":[{"slug":"gpt-6.1-sol","base_instructions":"a < b"},{"slug":"gpt-own","max_output_tokens":7},{"slug":"gpt-unknown"}]}`))
	models := decodeCatalog(t, mergeCodexCatalog(own, []route.ServedModel{
		servedModel("GPT-6.1-Sol", "pluxy/codex", limit(128000)), servedModel("gpt-own", "pluxy/codex", limit(9)), servedModel("gpt-unknown", "pluxy/codex", nil),
		servedModel("claude-opus-5-5", "pluxy/claude", limit(64000)), servedModel("grok-4", "pluxy/xai", nil),
	}, "0.174.0"))
	for i, want := range []any{128000.0, 7.0, nil, 64000.0, nil} {
		if got := models[i]["max_output_tokens"]; got != want {
			t.Errorf("%v: max_output_tokens = %v, want %v", models[i]["slug"], got, want)
		}
	}
	if models[0]["base_instructions"] != "a < b" {
		t.Errorf("instructions = %q", models[0]["base_instructions"])
	}
}

func TestCodexCatalogKeepsNonChatModelsOut(t *testing.T) {
	served := []route.ServedModel{
		servedModel("gpt-image-2", "pluxy/codex", nil),
		servedModel("text-embedding-3-small", "pluxy/openai-compatible", nil),
		servedModel("imagine", "pluxy/xai", func(m *route.ServedModel) { m.OutputModalities = []string{"IMAGE"} }),
		servedModel("gemini-embedder", "pluxy/gemini", func(m *route.ServedModel) { m.GenerationMethods = []string{"embedContent"} }),
		servedModel("grok-4", "pluxy/xai", nil),
	}
	got := catalogSlugs(t, mergeCodexCatalog(nil, served, "0.174.0"))
	if !slices.Equal(got, []string{"grok-4"}) {
		t.Errorf("catalog slugs = %v, want only grok-4", got)
	}
}

func TestCodexCatalogMergesTheExtensionsEntries(t *testing.T) {
	own, ok := parseCatalogEntries([]byte(`{"models":[{"slug":"team/gpt-6-luna","priority":30,"base_instructions":"luna"},{"slug":"team/gpt-6.1-sol","priority":10,"base_instructions":"sol"}]}`))
	if !ok {
		t.Fatal("entries not parsed")
	}
	served := []route.ServedModel{
		servedModel("claude-opus-5-5", "pluxy/claude", nil),
		servedModel("team/gpt-6.1-sol", "pluxy/codex", nil),
		servedModel("Team/GPT-6-Luna", "pluxy/codex", nil),
		servedModel("grok-4", "pluxy/xai", nil),
	}
	models := decodeCatalog(t, mergeCodexCatalog(own, served, "0.174.0"))
	var slugs []string
	for _, m := range models {
		slugs = append(slugs, m["slug"].(string))
	}
	if !slices.Equal(slugs, []string{"team/gpt-6.1-sol", "team/gpt-6-luna", "claude-opus-5-5", "grok-4"}) {
		t.Fatalf("slugs = %v, want the extension's entries by priority, then the other models once each", slugs)
	}
	if models[0]["base_instructions"] != "sol" || models[2]["priority"].(float64) >= models[3]["priority"].(float64) {
		t.Errorf("models = %v", models)
	}
}

func TestCatalogAddsOtherProvidersToTheExtensionsEntries(t *testing.T) {
	g, _, _, _ := catalogGeneration(t, []route.Account{
		{ID: "c", Extension: "pluxy/codex", Models: []route.ModelEntry{{Name: "gpt-6.1-sol"}}},
		{ID: "x", Extension: "pluxy/xai", Models: []route.ModelEntry{{Name: "grok-4"}, {Name: "grok-imagine-image"}}},
	})
	g.Endpoint = func(context.Context, string, protocol.Account, llm.Request) route.Stream {
		evs := bodyReply("application/json", `{"models":[{"slug":"gpt-6.1-sol","priority":1,"base_instructions":"sol"}]}`)
		evs[0].Response.Format = "codex.models"
		return &events{evs: evs}
	}
	w := catalogGET(t, g)
	got := catalogSlugs(t, w.Body.Bytes())
	if w.Code != 200 || !slices.Equal(got, []string{"gpt-6.1-sol", "grok-4"}) {
		t.Errorf("catalog: status %d slugs %v body %s", w.Code, got, w.Body)
	}
}
