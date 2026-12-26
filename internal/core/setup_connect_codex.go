package core

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/management"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

func (c *Core) codexEntries(ctx context.Context) map[string]json.RawMessage {
	s, release := c.acquire()
	defer release()
	return s.Router.NativeEntries(ctx, codexExtension, protocol.NativeModelsCodex)
}

func codexConnectModels(served []route.ServedModel, entries map[string]json.RawMessage) []connectModel {
	var own, others []connectModel
	for _, m := range served {
		switch {
		case !m.AnswersChat():
		case m.Extension == codexExtension:
			own = append(own, codexConnectModel(m))
		default:
			others = append(others, codexConnectModel(m))
		}
	}
	slices.SortStableFunc(own, func(a, b connectModel) int {
		return cmp.Compare(codexPriority(entries, a), codexPriority(entries, b))
	})
	models := append(own, others...)
	return models[:min(len(models), maxToolModels)]
}

func (c *Core) CodexModels(ctx context.Context) management.CodexModels {
	entries := c.codexEntries(ctx)
	models, _ := codexImportInput(codexConnectModels(c.modelsForTool(ctx, "codex"), entries))["models"].([]map[string]any)
	withCodexEntries(models, entries)
	return management.CodexModels{Models: models}
}

func codexPriority(entries map[string]json.RawMessage, m connectModel) int {
	entry := struct {
		Priority int `json:"priority"`
	}{Priority: 1 << 30}
	_ = json.Unmarshal(entries[cmp.Or(m.Upstream, m.ID)], &entry)
	return entry.Priority
}

func withCodexEntries(models any, entries map[string]json.RawMessage) {
	list, _ := models.([]map[string]any)
	for _, m := range list {
		if other, _ := m["non_codex"].(bool); other {
			continue
		}
		slug, _ := m["slug"].(string)
		upstream, _ := m["upstream"].(string)
		var entry map[string]any
		if json.Unmarshal(entries[cmp.Or(upstream, slug)], &entry) != nil || entry == nil {
			continue
		}
		if name, _ := m["display_name"].(string); strings.TrimSpace(name) != "" {
			entry["display_name"] = strings.TrimSpace(name)
		}
		m["entry"] = entry
	}
}

func withEntriesOf(models, asked any) {
	list, _ := models.([]map[string]any)
	from, _ := asked.([]map[string]any)
	entries := map[any]any{}
	for _, m := range from {
		if entry, ok := m["entry"]; ok {
			entries[m["slug"]] = entry
		}
	}
	for _, m := range list {
		if entry, ok := entries[m["slug"]]; ok {
			m["entry"] = entry
		}
	}
}

func firstListedCodexModel(imported []json.RawMessage, own []string) string {
	for _, raw := range imported {
		var m struct {
			Slug    string `json:"slug"`
			Visible bool   `json:"visible"`
		}
		if json.Unmarshal(raw, &m) == nil && m.Visible && slices.Contains(own, m.Slug) {
			return m.Slug
		}
	}
	return ""
}

var codexFieldsKeptTogether = [][]string{
	{"display_name"}, {"description"}, {"visible"}, {"tool_search"}, {"input_modalities"},
	{"reasoning", "default_reasoning"},
	{"context_window", "max_context_window", "effective_context_window_percent", "auto_compact_token_limit"},
}

func renewCodexModels(settings json.RawMessage, imported []json.RawMessage) (json.RawMessage, error) {
	var all map[string]json.RawMessage
	var listed []json.RawMessage
	if json.Unmarshal(settings, &all) != nil || json.Unmarshal(all["models"], &listed) != nil || len(listed) == 0 {
		return settings, nil
	}
	have := map[string]map[string]json.RawMessage{}
	for _, raw := range listed {
		var m map[string]json.RawMessage
		if err := json.Unmarshal(raw, &m); err != nil {
			return nil, fmt.Errorf("reading a model of Codex's catalog: %w", err)
		}
		have[catalogSlug(raw)] = m
	}
	models := make([]json.RawMessage, 0, len(listed)+len(imported))
	for _, raw := range imported {
		old, slug := have[catalogSlug(raw)], catalogSlug(raw)
		delete(have, slug)
		renewed, err := renewCodexModel(raw, old)
		if err != nil {
			return nil, err
		}
		models = append(models, renewed)
	}
	for _, raw := range listed {
		if _, left := have[catalogSlug(raw)]; left && len(models) < maxToolModels {
			models = append(models, raw)
		}
	}
	var err error
	if all["models"], err = json.Marshal(models); err != nil {
		return nil, err
	}
	return json.Marshal(all)
}

func renewCodexModel(imported json.RawMessage, old map[string]json.RawMessage) (json.RawMessage, error) {
	if old == nil {
		return imported, nil
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(imported, &m); err != nil {
		return nil, fmt.Errorf("reading a model of Codex's catalog: %w", err)
	}
	var edited []string
	marked := json.Unmarshal(old["edited"], &edited) == nil
	for _, fields := range codexFieldsKeptTogether {
		if marked && !slices.ContainsFunc(fields, func(f string) bool { return slices.Contains(edited, f) }) {
			continue
		}
		for _, f := range fields {
			if v, ok := old[f]; ok {
				m[f] = v
			}
		}
	}
	return json.Marshal(m)
}
