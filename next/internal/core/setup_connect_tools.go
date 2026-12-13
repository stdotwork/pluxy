package core

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/stdotwork/pluxy/next/internal/route"
)

const (
	maxToolModels     = 256
	maxDesktopModels  = 16
	defaultWindow     = 200000
	maxToolModelRunes = 240
)

var grokEfforts = []string{"none", "minimal", "low", "medium", "high", "xhigh", "max"}

var attachmentNames = []string{
	"claude", "gemini", "gpt-4o", "gpt-4.1", "gpt-5", "o3", "o4", "qwen-vl", "qwen2.5-vl", "qwen3-vl",
	"glm-4v", "glm-4.5v", "pixtral", "llama-4", "kimi-vl", "doubao-vision", "step-1v", "internvl", "phi-4-multimodal",
}

type toolReadBack struct {
	State  string            `json:"state"`
	Reason string            `json:"reason"`
	Model  *string           `json:"model"`
	Models []json.RawMessage `json:"models"`
}

func chatModels(served []route.ServedModel) []route.ServedModel {
	var out []route.ServedModel
	for _, m := range served {
		if containsAny(strings.ToLower(m.ID), notChat) || !generatesContent(m.GenerationMethods) {
			continue
		}
		out = append(out, m)
	}
	return out
}

func usableModel(tool, id string) bool {
	if id == "" || utf8.RuneCountInString(id) > maxToolModelRunes || strings.ContainsFunc(id, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r)
	}) {
		return false
	}
	switch tool {
	case "opencode":
		return !strings.Contains(id, "#")
	case "omp":
		return !strings.ContainsAny(id, ",") && !strings.HasPrefix(id, "@") && !strings.HasPrefix(id, "*")
	case "hermes":
		return !strings.Contains(id, "${")
	case "claude-desktop":
		return strings.HasPrefix(strings.ToLower(id), "claude")
	}
	return true
}

func usableModels(tool string, served []route.ServedModel) []route.ServedModel {
	return slices.DeleteFunc(chatModels(served), func(m route.ServedModel) bool { return !usableModel(tool, m.ID) })
}

func modelIDs(models []route.ServedModel) []string {
	ids := make([]string, len(models))
	for i, m := range models {
		ids[i] = m.ID
	}
	return ids
}

func chosenModel(tool, asked string, current *string, ids []string) string {
	if asked != "" {
		return asked
	}
	existing := ""
	if current != nil {
		existing = strings.TrimSpace(*current)
	}
	if existing != "" && slices.Contains(ids, existing) {
		return existing
	}
	return cmp.Or(SuggestClientModel(tool, ids), existing)
}

func (c *Core) requireModel(ctx context.Context, id, name, asked string) error {
	if asked != "" || id == "claude-code" || id == "codex" {
		return nil
	}
	if len(usableModels(id, c.ServedModels(ctx))) > 0 {
		return nil
	}
	why := "pluxy serves no model yet, and %s needs one to start with: add an account first, or name a model with --model"
	if id == "claude-desktop" {
		why = "pluxy serves no Claude model yet, and %s takes only Claude model names: add an account that serves one, or name a model with --model"
	}
	return &editError{http.StatusUnprocessableEntity, "refused", fmt.Sprintf(why, name)}
}

func (c *Core) toolConnectInput(id, model string, p toolPreview, served []route.ServedModel) (map[string]any, string, error) {
	var rb toolReadBack
	if err := json.Unmarshal(p.readBack(), &rb); err != nil {
		return nil, "", fmt.Errorf("reading what %s's add-on read back: %w", id, err)
	}
	if rb.State == stateRefused {
		return nil, "", &errNotOurs{why: rb.Reason}
	}
	usable := usableModels(id, served)
	ids := modelIDs(usable)
	chosen := chosenModel(id, model, rb.Model, ids)
	input := map[string]any{}
	switch id {
	case "opencode":
		if chosen == "" {
			return nil, "", noModelToStart(id)
		}
		input["model"] = chosen
		input["models"] = openCodeModels(rb.Models, usable, chosen)
	case "grok-build":
		if chosen == "" {
			return nil, "", noModelToStart(id)
		}
		input["model"] = chosen
		input["models"] = grokModels(rb.Models, usable, chosen)
	case "claude-desktop":
		rows := desktopModels(rb.Models, ids, model)
		if len(rows) == 0 {
			return nil, "", noModelToStart(id)
		}
		input["models"] = rows
		chosen = rows[0]["model"].(string)
	default:
		if chosen == "" {
			return nil, "", noModelToStart(id)
		}
		input["model"] = chosen
		if id == "pi" && p.CreateFolder != nil {
			input["create_folder"] = p.CreateFolder
		}
	}
	return input, chosen, nil
}

func noModelToStart(id string) error {
	spec, _ := clientSpecByID(id)
	return &editError{http.StatusUnprocessableEntity, "refused", fmt.Sprintf(
		"pluxy serves no model %s can start with: add an account first, or name a model with --model", spec.name)}
}

func attachmentDefault(m route.ServedModel) bool {
	if len(m.InputModalities) > 0 {
		return slices.ContainsFunc(m.InputModalities, func(s string) bool { return strings.EqualFold(s, "image") })
	}
	if m.Capabilities != nil && m.Capabilities.Vision {
		return true
	}
	return containsAny(strings.ToLower(m.ID), attachmentNames)
}

func shownName(m route.ServedModel) string {
	if m.DisplayName == m.ID {
		return ""
	}
	return m.DisplayName
}

func openCodeModels(have []json.RawMessage, served []route.ServedModel, chosen string) []map[string]any {
	var out []map[string]any
	seen := map[string]bool{}
	for _, raw := range have {
		var m struct {
			ID         string `json:"id"`
			Name       string `json:"name"`
			Attachment bool   `json:"attachment"`
		}
		if json.Unmarshal(raw, &m) != nil || m.ID == "" || seen[m.ID] {
			continue
		}
		seen[m.ID] = true
		out = append(out, map[string]any{"id": m.ID, "name": m.Name, "attachment": m.Attachment})
	}
	add := func(m route.ServedModel) {
		if seen[m.ID] || len(out) >= maxToolModels {
			return
		}
		seen[m.ID] = true
		out = append(out, map[string]any{"id": m.ID, "name": shownName(m), "attachment": attachmentDefault(m)})
	}
	if !seen[chosen] {
		i := slices.IndexFunc(served, func(m route.ServedModel) bool { return m.ID == chosen })
		if i >= 0 {
			add(served[i])
		} else {
			seen[chosen] = true
			out = append(out, map[string]any{"id": chosen, "name": "", "attachment": false})
		}
	}
	for _, m := range served {
		add(m)
	}
	return out
}

func grokEffortsOf(m route.ServedModel) []string {
	var out []string
	if m.Capabilities == nil {
		return out
	}
	for _, e := range m.Capabilities.ReasoningLevels {
		if slices.Contains(grokEfforts, e) && !slices.Contains(out, e) {
			out = append(out, e)
		}
	}
	return out
}

func grokModels(have []json.RawMessage, served []route.ServedModel, chosen string) []map[string]any {
	var out []map[string]any
	seen := map[string]bool{}
	for _, raw := range have {
		var m struct {
			Model   string   `json:"model"`
			Name    *string  `json:"name"`
			Window  *int     `json:"context_window"`
			Efforts []string `json:"reasoning_efforts"`
		}
		if json.Unmarshal(raw, &m) != nil || m.Model == "" || seen[m.Model] {
			continue
		}
		seen[m.Model] = true
		name := ""
		if m.Name != nil && *m.Name != m.Model {
			name = *m.Name
		}
		window := defaultWindow
		if m.Window != nil && *m.Window > 0 {
			window = *m.Window
		}
		out = append(out, map[string]any{"model": m.Model, "name": name, "context_window": window, "reasoning_efforts": m.Efforts})
	}
	add := func(m route.ServedModel) {
		if seen[m.ID] || len(out) >= maxToolModels {
			return
		}
		seen[m.ID] = true
		window := defaultWindow
		if m.ContextLength > 0 {
			window = m.ContextLength
		}
		out = append(out, map[string]any{"model": m.ID, "name": shownName(m), "context_window": window, "reasoning_efforts": grokEffortsOf(m)})
	}
	if !seen[chosen] {
		i := slices.IndexFunc(served, func(m route.ServedModel) bool { return m.ID == chosen })
		if i >= 0 {
			add(served[i])
		} else {
			seen[chosen] = true
			out = append(out, map[string]any{"model": chosen, "name": "", "context_window": defaultWindow, "reasoning_efforts": []string{}})
		}
	}
	for _, m := range served {
		add(m)
	}
	return out
}

func desktopModels(have []json.RawMessage, ids []string, asked string) []map[string]any {
	var out []map[string]any
	seen := map[string]bool{}
	for _, raw := range have {
		var m struct {
			Model string `json:"model"`
			Alias string `json:"alias"`
			OneM  bool   `json:"one_m"`
		}
		if json.Unmarshal(raw, &m) != nil || m.Model == "" || len(out) >= maxDesktopModels {
			continue
		}
		name := cmp.Or(m.Alias, m.Model)
		if seen[strings.ToLower(name)] {
			continue
		}
		seen[strings.ToLower(name)] = true
		out = append(out, map[string]any{"model": m.Model, "alias": m.Alias, "one_m": m.OneM})
	}
	if asked != "" {
		i := slices.IndexFunc(out, func(r map[string]any) bool { return cmp.Or(r["alias"].(string), r["model"].(string)) == asked })
		if i < 0 {
			out = slices.Insert(out, 0, map[string]any{"model": asked, "alias": "", "one_m": false})
			if len(out) > maxDesktopModels {
				out = out[:maxDesktopModels]
			}
		} else if i > 0 {
			row := out[i]
			out = slices.Delete(out, i, i+1)
			out = slices.Insert(out, 0, row)
		}
		return out
	}
	if len(out) > 0 {
		return out
	}
	first := SuggestClientModel("claude-desktop", ids)
	rest := slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return id == first })
	for _, id := range append([]string{first}, rest...) {
		if id == "" || len(out) >= maxDesktopModels {
			continue
		}
		out = append(out, map[string]any{"model": id, "alias": "", "one_m": false})
	}
	return out
}
