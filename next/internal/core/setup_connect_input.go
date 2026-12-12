package core

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

const codexExtension = "pluxy/codex"

type connectModel struct {
	ID          string `json:"id"`
	Upstream    string `json:"upstream"`
	DisplayName string `json:"display_name,omitempty"`
	Extension   string `json:"extension"`
}

type codexAgents struct {
	Enabled    bool   `json:"enabled"`
	MaxThreads *int   `json:"max_threads"`
	Model      string `json:"model"`
	Effort     string `json:"effort"`
	Interrupt  bool   `json:"interrupt"`
}

type codexReadBack struct {
	State            string            `json:"state"`
	Reason           string            `json:"reason"`
	Model            *string           `json:"model"`
	ApprovalModel    string            `json:"approval_model"`
	RemoteCompaction bool              `json:"remote_compaction"`
	Agents           *codexAgents      `json:"agents"`
	Models           []json.RawMessage `json:"models"`
	CatalogBy        string            `json:"catalog_by"`
}

func codexByURL(settings json.RawMessage) bool {
	var rb codexReadBack
	return json.Unmarshal(settings, &rb) == nil && rb.State != "refused" && rb.CatalogBy == "url"
}

func codexURLConnectInput(settings json.RawMessage, createFolder any, served []connectModel, model string, suggest func([]string) string) (map[string]any, error) {
	var rb codexReadBack
	if err := json.Unmarshal(settings, &rb); err != nil {
		return nil, fmt.Errorf("reading what Codex's add-on read back: %w", err)
	}
	if rb.State == "refused" {
		return nil, &errNotOurs{why: rb.Reason}
	}
	if len(served) == 0 {
		return nil, errors.New("pluxy serves no model: add an account first")
	}
	var all, ofCodex []string
	for _, m := range served {
		all = append(all, m.ID)
		if m.Extension == codexExtension {
			ofCodex = append(ofCodex, m.ID)
		}
	}
	switch {
	case model != "":
	case rb.Model != nil && slices.Contains(all, strings.TrimSpace(*rb.Model)):
		model = strings.TrimSpace(*rb.Model)
	default:
		model = cmp.Or(suggest(ofCodex), suggest(all))
	}
	if model == "" {
		return nil, errors.New("pluxy serves no model Codex can start with: add an account first")
	}
	if !slices.Contains(all, model) {
		return nil, fmt.Errorf("pluxy does not serve %s", model)
	}
	agents := codexAgents{Enabled: true, Interrupt: true}
	if rb.Agents != nil {
		agents = *rb.Agents
	}
	input := map[string]any{
		"catalog":           "url",
		"model":             model,
		"remote_compaction": rb.RemoteCompaction,
		"agents":            agents,
	}
	if createFolder != nil {
		input["create_folder"] = createFolder
	}
	return input, nil
}

func codexImportInput(served []connectModel) map[string]any {
	models := make([]map[string]any, 0, len(served))
	for _, m := range served {
		upstream := m.Upstream
		if upstream == "" {
			upstream = m.ID
		}
		models = append(models, map[string]any{
			"slug":         m.ID,
			"upstream":     upstream,
			"display_name": m.DisplayName,
			"non_codex":    m.Extension != codexExtension,
		})
	}
	return map[string]any{"models": models}
}

func codexConnectInput(settings json.RawMessage, createFolder any, imported []json.RawMessage, model string, suggest func([]string) string) (map[string]any, error) {
	var rb codexReadBack
	if err := json.Unmarshal(settings, &rb); err != nil {
		return nil, fmt.Errorf("reading what Codex's add-on read back: %w", err)
	}
	if rb.State == "refused" {
		return nil, &errNotOurs{why: rb.Reason}
	}
	agents := codexAgents{Enabled: true, Interrupt: true}
	if rb.Agents != nil {
		agents = *rb.Agents
	}
	models := slices.Clone(rb.Models)
	slugs := make([]string, 0, len(models)+len(imported))
	for _, m := range models {
		slugs = append(slugs, catalogSlug(m))
	}
	for _, m := range imported {
		if s := catalogSlug(m); !slices.Contains(slugs, s) {
			models = append(models, m)
			slugs = append(slugs, s)
		}
	}
	if len(models) == 0 {
		return nil, errors.New("pluxy serves no model Codex has a template for: add an account first")
	}
	switch {
	case model != "":
	case rb.Model != nil && slices.Contains(slugs, strings.TrimSpace(*rb.Model)):
		model = strings.TrimSpace(*rb.Model)
	default:
		model = suggest(slugs)
	}
	if !slices.Contains(slugs, model) {
		return nil, fmt.Errorf("pluxy cannot list %s in Codex's models: Codex has no template for it", model)
	}
	entries := make([]map[string]any, 0, len(models))
	for _, raw := range models {
		var m map[string]any
		if err := json.Unmarshal(raw, &m); err != nil {
			return nil, fmt.Errorf("reading a model of Codex's catalog: %w", err)
		}
		delete(m, "system_prompt_chars")
		if p, _ := m["system_prompt"].(string); strings.TrimSpace(p) != "" {
			m["system_prompt"] = strings.TrimSpace(p)
		} else {
			delete(m, "system_prompt")
		}
		entries = append(entries, m)
	}
	input := map[string]any{
		"model":             model,
		"approval_model":    rb.ApprovalModel,
		"remote_compaction": rb.RemoteCompaction,
		"agents":            agents,
		"models":            entries,
	}
	if createFolder != nil {
		input["create_folder"] = createFolder
	}
	return input, nil
}

func catalogSlug(raw json.RawMessage) string {
	var m struct {
		Slug string `json:"slug"`
	}
	_ = json.Unmarshal(raw, &m)
	return m.Slug
}

var (
	claudeRoles         = []string{"opus", "sonnet", "haiku", "fable"}
	claudeDefaultModels = map[string]string{"opus": "claude-opus-5-5", "sonnet": "claude-sonnet-5-5", "haiku": "claude-haiku-5-5", "fable": ""}
	oneMSuffix          = regexp.MustCompile(`(?i)(\s*\[1m\])+$`)
)

const (
	claudeWindowDefault = 200000
	claudeCompactPct    = 90
)

type claudeReadBack struct {
	State              string  `json:"state"`
	Reason             string  `json:"reason"`
	StartupModel       *string `json:"startup_model"`
	SubagentModel      *string `json:"subagent_model"`
	MaxContextTokens   *int    `json:"max_context_tokens"`
	AutoCompactPct     *int    `json:"auto_compact_pct"`
	DisableAutoCompact bool    `json:"disable_auto_compact"`
}

func bareModel(m string) string { return oneMSuffix.ReplaceAllString(strings.TrimSpace(m), "") }

var claudeTiers = []string{"fable", "opus", "sonnet", "haiku"}

func nearestServed(models map[string]string, served []string) {
	best := SuggestClientModel("claude-code", served)
	if best == "" {
		return
	}
	var live []int
	for i, r := range claudeTiers {
		if m := bareModel(models[r]); m != "" && slices.Contains(served, m) {
			live = append(live, i)
		}
	}
	for i, r := range claudeTiers {
		if slices.Contains(live, i) || models[r] != claudeDefaultModels[r] || models[r] == "" {
			continue
		}
		near := -1
		for _, j := range live {
			if near < 0 || abs(j-i) < abs(near-i) {
				near = j
			}
		}
		if near < 0 {
			models[r] = best
		} else {
			models[r] = bareModel(models[claudeTiers[near]])
		}
	}
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

func claudeCodeConnectInput(settings json.RawMessage, createFolder any, served []string, model string) (map[string]any, error) {
	var rb claudeReadBack
	if err := json.Unmarshal(settings, &rb); err != nil {
		return nil, fmt.Errorf("reading what Claude Code's add-on read back: %w", err)
	}
	if rb.State == "refused" {
		return nil, &errNotOurs{why: rb.Reason}
	}
	var fields map[string]json.RawMessage
	_ = json.Unmarshal(settings, &fields)
	models := map[string]string{}
	oneM := map[string]bool{}
	for _, r := range claudeRoles {
		models[r] = claudeDefaultModels[r]
		var m string
		if json.Unmarshal(fields[r], &m) == nil && m != "" {
			models[r] = m
		}
		var on bool
		_ = json.Unmarshal(fields[r+"_1m"], &on)
		oneM[r] = (r != "fable" || strings.TrimSpace(models["fable"]) != "") && on
	}
	startup := ""
	switch {
	case rb.StartupModel != nil:
		startup = *rb.StartupModel
	case rb.State == "not-configured":
		startup = "opus"
	}
	subagent := ""
	if rb.SubagentModel != nil {
		subagent = *rb.SubagentModel
	}
	window, pct := claudeWindowDefault, claudeCompactPct
	if rb.MaxContextTokens != nil && *rb.MaxContextTokens != 0 {
		window = *rb.MaxContextTokens
	}
	if rb.AutoCompactPct != nil && *rb.AutoCompactPct != 0 {
		pct = *rb.AutoCompactPct
	}
	if rb.State == "not-configured" {
		nearestServed(models, served)
	}
	if model != "" {
		models["opus"], models["sonnet"], models["haiku"] = model, model, model
	}
	input := map[string]any{}
	if createFolder != nil {
		input["create_folder"] = createFolder
	}
	for _, r := range claudeRoles {
		input[r] = strings.TrimSpace(models[r])
		input[r+"_1m"] = (r != "fable" || strings.TrimSpace(models[r]) != "") && oneM[r]
	}
	input["startup_model"] = strings.TrimSpace(startup)
	input["subagent_model"] = strings.TrimSpace(subagent)
	input["max_context_tokens"] = window
	input["auto_compact_pct"] = pct
	input["disable_auto_compact"] = rb.DisableAutoCompact
	return input, nil
}
