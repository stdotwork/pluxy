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

	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/sdk/llm"
)

const (
	maxToolModels     = 256
	maxDesktopModels  = 16
	defaultWindow     = 200000
	maxToolModelRunes = 240
)

var grokEfforts = []string{"none", "minimal", "low", "medium", "high", "xhigh", "max"}

type toolReadBack struct {
	State  string            `json:"state"`
	Reason string            `json:"reason"`
	Model  *string           `json:"model"`
	Models []json.RawMessage `json:"models"`
}

func chatModels(served []route.ServedModel) []route.ServedModel {
	var out []route.ServedModel
	for _, m := range served {
		if m.AnswersChat() {
			out = append(out, m)
		}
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
	case "opencode", "kilo":
		return !strings.Contains(id, "#")
	case "gemini-cli":
		return !strings.ContainsAny(id, "\"'`#\\$")
	case "omp":
		return !strings.ContainsAny(id, ",") && !strings.HasPrefix(id, "@") && !strings.HasPrefix(id, "*")
	case "hermes":
		return !strings.Contains(id, "${")
	case "claude-desktop":
		return claudeDesktopName(id)
	}
	return true
}

var claudeDesktopWords = append([]string{"claude", "anthropic"}, claudeDesktopFamilies...)

func claudeDesktopName(id string) bool {
	n := strings.ToLower(id)
	return slices.ContainsFunc(claudeDesktopWords, func(word string) bool { return strings.Contains(n, word) })
}

var claudeCodeAliases = []string{"best", "opus", "sonnet", "haiku", "fable", "opusplan"}

func (c *Core) checkAskedModel(ctx context.Context, tool, model string) error {
	if model == "" {
		return nil
	}
	name := model
	if tool == "claude-code" {
		name = bareModel(model)
		if slices.Contains(claudeCodeAliases, strings.ToLower(name)) {
			return nil
		}
	}
	served := chatModels(c.ServedModels(ctx))
	i := slices.IndexFunc(served, func(m route.ServedModel) bool { return m.ID == name })
	if i < 0 {
		return notServed(model)
	}
	if tool == "claude-desktop" && !claudeDesktopName(name) {
		return claudeDesktopRename(served[i])
	}
	return nil
}

func notServed(model string) error {
	return &editError{http.StatusUnprocessableEntity, "refused",
		fmt.Sprintf("pluxy does not serve %s: pluxy model list shows the models it serves", model)}
}

const claudeDesktopExampleName = "claude-sonnet-5-mine"

func claudeDesktopRename(m route.ServedModel) error {
	upstream, account := cmp.Or(m.Upstream, m.ID), "<account>"
	if len(m.Accounts) > 0 {
		account = m.Accounts[0]
	}
	return &editError{http.StatusUnprocessableEntity, "refused", fmt.Sprintf(
		"Claude Desktop takes only Claude model names, and %[1]s is not one. Give it a Claude name first, such as %[4]s, on the account that serves it: "+
			"in the panel, Accounts, %[3]s, More options, Edit settings, Account model aliases, Add alias, with Keep the original model in listings on; "+
			"or pluxy account set %[3]s 'model_alias=[{\"name\":\"%[2]s\",\"alias\":\"%[4]s\",\"fork\":true}]', which replaces that account's other aliases. "+
			"Then connect Claude Desktop with that name: pluxy tool connect claude-desktop --model %[4]s",
		m.ID, upstream, account, claudeDesktopExampleName)}
}

func usableModels(tool string, served []route.ServedModel) []route.ServedModel {
	return slices.DeleteFunc(chatModels(served), func(m route.ServedModel) bool { return !usableModel(tool, m.ID) })
}

func providerModelIDs(served []route.ServedModel, model string) []string {
	i := slices.IndexFunc(served, func(m route.ServedModel) bool { return m.ID == model })
	if i < 0 {
		return modelIDs(served)
	}
	return modelIDs(slices.DeleteFunc(slices.Clone(served), func(m route.ServedModel) bool { return m.Extension != served[i].Extension }))
}

func modelIDs(models []route.ServedModel) []string {
	ids := make([]string, len(models))
	for i, m := range models {
		ids[i] = m.ID
	}
	return ids
}

func chosenModel(tool, asked string, current *string, served []route.ServedModel) string {
	if asked != "" {
		return asked
	}
	existing := ""
	if current != nil {
		existing = strings.TrimSpace(*current)
	}
	if existing != "" && slices.ContainsFunc(served, func(m route.ServedModel) bool { return m.ID == existing }) {
		return existing
	}
	return cmp.Or(suggestServed(tool, served), existing)
}

func (c *Core) requireModel(ctx context.Context, id, name, asked string, connected bool) error {
	named := asked != "" && (id != "claude-code" || !claudeCodeAlias(asked))
	if named || connected || id == "codex" {
		return nil
	}
	if len(usableModels(id, c.ServedModels(ctx))) > 0 {
		return nil
	}
	why := "pluxy serves no model yet, and %s needs one to start with: add an account first"
	if id == "claude-desktop" {
		why = "pluxy serves no Claude model yet, and %s takes only Claude model names: add an account that serves one, or give a model a Claude name " +
			"(an alias on its account: Accounts, the account, More options, Edit settings in the panel) and name it with --model"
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
	own := ownModels(id, usable)
	chosen := chosenModel(id, model, rb.Model, usable)
	input := map[string]any{}
	switch id {
	case "opencode", "kilo":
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
		input["web_search"] = searchModel(usable, chosen)
		input["session_summary"] = smallModel(chosen, providerModelIDs(usable, chosen))
	case "claude-desktop":
		rows := desktopModels(rb.Models, ids, own, model)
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
		if id == "gemini-cli" {
			input["helper_bases"] = geminiHelperBases()
			input["helpers"] = geminiHelpers(chosen, providerModelIDs(usable, chosen), ids)
		}
		if id == "pi" && p.CreateFolder != nil {
			input["create_folder"] = p.CreateFolder
		}
	}
	return input, chosen, nil
}

func noModelToStart(id string) error {
	spec, _ := clientSpecByID(id)
	return &editError{http.StatusUnprocessableEntity, "refused", fmt.Sprintf(
		"pluxy serves no model %s can start with: add an account that serves one first", spec.name)}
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
	servedAs := func(id string) (route.ServedModel, bool) {
		i := slices.IndexFunc(served, func(m route.ServedModel) bool { return m.ID == id })
		if i < 0 {
			return route.ServedModel{}, false
		}
		return served[i], true
	}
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
		row := map[string]any{"id": m.ID, "name": m.Name, "attachment": m.Attachment}
		if sm, ok := servedAs(m.ID); ok {
			openCodeMetadata(row, sm)
		}
		out = append(out, row)
	}
	add := func(m route.ServedModel) {
		if seen[m.ID] || len(out) >= maxToolModels {
			return
		}
		seen[m.ID] = true
		row := map[string]any{"id": m.ID, "name": shownName(m), "attachment": m.AcceptsImages()}
		openCodeMetadata(row, m)
		out = append(out, row)
	}
	if !seen[chosen] {
		if m, ok := servedAs(chosen); ok {
			add(m)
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

func openCodeMetadata(row map[string]any, m route.ServedModel) {
	if m.ContextLength > 0 && m.MaxOutputTokens > 0 {
		row["limit"] = map[string]int{"context": m.ContextLength, "output": min(m.MaxOutputTokens, m.ContextLength)}
	}
	if m.Capabilities == nil {
		return
	}
	row["reasoning"] = m.Capabilities.Reasoning
	var efforts []string
	for _, l := range m.Capabilities.ReasoningLevels {
		if slices.Contains(llm.ThinkingLevels, l) && !slices.Contains(efforts, l) {
			efforts = append(efforts, l)
		}
	}
	if m.Capabilities.Reasoning && len(efforts) > 0 {
		row["efforts"] = efforts
	}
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

var searchesTheWeb = []string{"pluxy/xai", "pluxy/claude", "pluxy/codex", "pluxy/gemini", "pluxy/antigravity", "pluxy/meta"}

func searchModel(served []route.ServedModel, chosen string) string {
	able := slices.DeleteFunc(slices.Clone(served), func(m route.ServedModel) bool { return !slices.Contains(searchesTheWeb, m.Extension) })
	ids := chatNames(modelIDs(able))
	if slices.Contains(ids, chosen) {
		return chosen
	}
	return bestModelName(ids)
}

func grokModels(have []json.RawMessage, served []route.ServedModel, chosen string) []map[string]any {
	var out []map[string]any
	seen := map[string]bool{}
	windows := map[string]int{}
	for _, m := range served {
		windows[m.ID] = m.ContextLength
	}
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
		window := cmp.Or(max(windows[m.Model], 0), defaultWindow)
		if m.Window != nil && *m.Window > 0 && *m.Window != defaultWindow {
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

func desktopModels(have []json.RawMessage, ids, own []string, asked string) []map[string]any {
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
	first := SuggestClientModel("claude-desktop", ids, own)
	rest := slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return id == first })
	for _, id := range append([]string{first}, rest...) {
		if id == "" || len(out) >= maxDesktopModels {
			continue
		}
		out = append(out, map[string]any{"model": id, "alias": "", "one_m": false})
	}
	return out
}
