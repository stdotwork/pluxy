package core

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/internal/server"
	"github.com/stdotwork/pluxy/management"
)

const codexExtension = "pluxy/codex"

type connectModel struct {
	ID          string `json:"id"`
	Upstream    string `json:"upstream"`
	DisplayName string `json:"display_name,omitempty"`
	Extension   string `json:"extension"`

	Description     string   `json:"description,omitempty"`
	ContextWindow   int      `json:"context_window,omitempty"`
	Reasoning       []string `json:"reasoning,omitempty"`
	InputModalities []string `json:"input_modalities,omitempty"`
}

type codexAgents struct {
	Enabled    bool   `json:"enabled"`
	MaxThreads *int   `json:"max_threads"`
	Model      string `json:"model"`
	Effort     string `json:"effort"`
	Interrupt  bool   `json:"interrupt"`
}

type codexReadBack struct {
	State         string            `json:"state"`
	Reason        string            `json:"reason"`
	Model         *string           `json:"model"`
	ApprovalModel string            `json:"approval_model"`
	Agents        *codexAgents      `json:"agents"`
	Models        []json.RawMessage `json:"models"`
}

func codexImportInput(served []connectModel) map[string]any {
	models := make([]map[string]any, 0, len(served))
	for _, m := range served {
		upstream := m.Upstream
		if upstream == "" {
			upstream = m.ID
		}
		entry := map[string]any{
			"slug":         m.ID,
			"upstream":     upstream,
			"display_name": m.DisplayName,
			"non_codex":    m.Extension != codexExtension,
		}
		if m.Description != "" {
			entry["description"] = m.Description
		}
		if m.ContextWindow > 0 {
			entry["context_window"] = m.ContextWindow
		}
		if len(m.Reasoning) > 0 {
			entry["reasoning"] = m.Reasoning
		}
		if len(m.InputModalities) > 0 {
			entry["input_modalities"] = m.InputModalities
		}
		models = append(models, entry)
	}
	return map[string]any{"models": models}
}

func codexConnectInput(settings json.RawMessage, createFolder any, served []connectModel, imported []json.RawMessage, model string, suggest func(names, own []string) string) (map[string]any, error) {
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
	if len(served) == 0 {
		return nil, errors.New("pluxy serves no model: add an account first")
	}
	all := make([]string, len(served))
	var own []string
	for i, m := range served {
		all[i] = m.ID
		if m.Extension == codexExtension {
			own = append(own, m.ID)
		}
	}
	switch {
	case model != "":
		if !slices.Contains(all, model) {
			return nil, notServed(model)
		}
	case rb.Model != nil && (slices.Contains(slugs, strings.TrimSpace(*rb.Model)) || slices.Contains(all, strings.TrimSpace(*rb.Model))):
		model = strings.TrimSpace(*rb.Model)
	default:
		model = cmp.Or(suggest(slugs, own), suggest(all, own))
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
		"model":          model,
		"approval_model": rb.ApprovalModel,
		"agents":         agents,
		"models":         entries,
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
	claudeWindowMax     = 1000000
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

func isASCIILetter(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

func isASCIIDigit(b byte) bool {
	return b >= '0' && b <= '9'
}

func hasAlphaWord(s, word string) bool {
	for i := 0; i < len(s); {
		j := strings.Index(s[i:], word)
		if j < 0 {
			return false
		}
		start := i + j
		end := start + len(word)
		if (start == 0 || !isASCIILetter(s[start-1])) && (end == len(s) || !isASCIILetter(s[end])) {
			return true
		}
		i = start + 1
	}
	return false
}

type tierRank struct {
	version []int
	date    int
	length  int
}

func parseTierRank(id string) tierRank {
	lower := strings.ToLower(id)
	var version []int
	date := 0
	for i := 0; i < len(lower); {
		if !isASCIIDigit(lower[i]) {
			i++
			continue
		}
		j := i
		for j < len(lower) && isASCIIDigit(lower[j]) {
			j++
		}
		if j < len(lower) && isASCIILetter(lower[j]) {
			i = j
			continue
		}
		seg := lower[i:j]
		if len(seg) <= 9 {
			n := 0
			for k := 0; k < len(seg); k++ {
				n = n*10 + int(seg[k]-'0')
			}
			if len(seg) == 8 && strings.HasPrefix(seg, "20") {
				if n > date {
					date = n
				}
			} else if len(version) < 3 {
				version = append(version, n)
			}
		}
		i = j
	}
	return tierRank{version: version, date: date, length: len(id)}
}

func betterTierRank(a, b tierRank) bool {
	n := max(len(a.version), len(b.version))
	for i := 0; i < n; i++ {
		av, bv := 0, 0
		if i < len(a.version) {
			av = a.version[i]
		}
		if i < len(b.version) {
			bv = b.version[i]
		}
		if av != bv {
			return av > bv
		}
	}
	if (a.date == 0) != (b.date == 0) {
		return a.date == 0
	}
	if a.date != b.date {
		return a.date > b.date
	}
	return a.length < b.length
}

func bestTierModel(role string, pool []string) string {
	best := ""
	var bestRank tierRank
	for _, id := range pool {
		lower := strings.ToLower(id)
		if !strings.Contains(lower, "claude") || !hasAlphaWord(lower, role) {
			continue
		}
		rank := parseTierRank(id)
		if best == "" || betterTierRank(rank, bestRank) {
			best = id
			bestRank = rank
		}
	}
	return best
}

func chatNames(names []string) []string {
	var out []string
	for _, n := range names {
		if !route.NonChatName(n) {
			out = append(out, n)
		}
	}
	return out
}

func nearestServed(models map[string]string, served, own []string, open func(role string) bool) {
	best := SuggestClientModel("claude-code", served, own)
	if best == "" {
		return
	}
	pool := chatNames(own)
	if len(pool) == 0 {
		pool = chatNames(served)
	}
	var live []int
	for i, r := range claudeTiers {
		m := bareModel(models[r])
		if !open(r) {
			if m != "" && tierServed(served, m) {
				live = append(live, i)
			}
			continue
		}
		if picked := bestTierModel(r, pool); picked != "" {
			models[r] = picked
			live = append(live, i)
		}
	}
	for i, r := range claudeTiers {
		if slices.Contains(live, i) || !open(r) || models[r] == "" {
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

func claudeCodeAlias(m string) bool {
	return slices.Contains(claudeCodeAliases, strings.ToLower(bareModel(m)))
}

func tierServed(served []string, m string) bool {
	b := bareModel(m)
	return b == "" || slices.ContainsFunc(served, func(s string) bool { return route.SameModel(s, b) })
}

func claudeServes(served []string, m string) bool {
	return tierServed(served, m) || claudeCodeAlias(m)
}

func claudeCodeServed(served []route.ServedModel) ([]string, []string) {
	chat := usableModels("claude-code", served)
	return modelIDs(chat), ownModels("claude-code", chat)
}

var claudeCodeFirstRun = json.RawMessage(`{"state":"not-configured"}`)

func claudeCodeStart(served, own []string) string {
	pool := chatNames(own)
	if len(pool) == 0 {
		pool = chatNames(served)
	}
	if !slices.ContainsFunc(claudeTiers, func(r string) bool { return bestTierModel(r, pool) != "" }) {
		return ""
	}
	choice, err := claudeCodeChoice(claudeCodeFirstRun, served, own, "")
	if m := choice.models["opus"]; err == nil && slices.Contains(served, m) {
		return m
	}
	return ""
}

func claudeCodeAliasTiers(asked string, served, own []string) map[string]string {
	if !claudeCodeAlias(asked) || tierServed(served, asked) {
		return nil
	}
	choice, err := claudeCodeChoice(claudeCodeFirstRun, served, own, asked)
	if err != nil {
		return nil
	}
	tiers := map[string]string{}
	for _, r := range claudeRoles {
		m := cmp.Or(choice.models[r], choice.models["sonnet"])
		if !slices.Contains(served, m) {
			m = ModelPlaceholder
		}
		tiers[r] = m
	}
	return tiers
}

func keptInPlaceOf(m string, served, own []string) string {
	suffix := strings.TrimPrefix(strings.TrimSpace(m), bareModel(m))
	lower := strings.ToLower(bareModel(m))
	for _, tier := range claudeTiers {
		if hasAlphaWord(lower, tier) {
			return tier + suffix
		}
	}
	return SuggestClientModel("claude-code", served, own) + suffix
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

type claudeChoice struct {
	models       map[string]string
	oneM         map[string]bool
	startup      string
	subagent     string
	window       int
	pct          int
	disable      bool
	changes      []management.ClientModelChange
	preselected  string
	preselecting bool
}

func claudeCodeChoice(settings json.RawMessage, served, own []string, model string) (claudeChoice, error) {
	var rb claudeReadBack
	if err := json.Unmarshal(settings, &rb); err != nil {
		return claudeChoice{}, fmt.Errorf("reading what Claude Code's add-on read back: %w", err)
	}
	if rb.State == "refused" {
		return claudeChoice{}, &errNotOurs{why: rb.Reason}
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
	choice := claudeChoice{models: models, oneM: oneM, window: window, pct: pct, disable: rb.DisableAutoCompact}
	kept := maps.Clone(models)
	fresh := rb.State == "not-configured"
	ownDefault := func(r string) bool { return rb.State != "configured" && kept[r] == claudeDefaultModels[r] }
	nearestServed(models, served, own, func(r string) bool {
		switch {
		case ownDefault(r):
			return true
		case fresh:
			return claudeCodeAlias(kept[r]) && !tierServed(served, kept[r])
		}
		return !tierServed(served, kept[r])
	})
	preselect := false
	for _, r := range claudeRoles {
		switch {
		case models[r] == kept[r]:
		case fresh || ownDefault(r):
			preselect = true
		default:
			models[r] += strings.TrimPrefix(strings.TrimSpace(kept[r]), bareModel(kept[r]))
			choice.changes = append(choice.changes, management.ClientModelChange{What: r, From: kept[r], To: models[r]})
		}
	}
	if preselect {
		choice.preselected, choice.preselecting = models["opus"], true
	}
	if !fresh && len(chatNames(served)) > 0 {
		replace := func(what string, m *string) {
			if !claudeServes(served, *m) {
				to := keptInPlaceOf(*m, served, own)
				choice.changes = append(choice.changes, management.ClientModelChange{What: what, From: *m, To: to})
				*m = to
			}
		}
		if model == "" {
			replace("startup", &startup)
		}
		replace("subagent", &subagent)
	}
	if model != "" {
		startup = model
	}
	choice.startup, choice.subagent = startup, subagent
	return choice, nil
}

func claudeCodeConnectInput(settings json.RawMessage, createFolder any, served, own []string, model string) (map[string]any, []management.ClientModelChange, error) {
	choice, err := claudeCodeChoice(settings, served, own, model)
	if err != nil {
		return nil, nil, err
	}
	input := map[string]any{}
	if createFolder != nil {
		input["create_folder"] = createFolder
	}
	for _, r := range claudeRoles {
		input[r] = strings.TrimSpace(choice.models[r])
		input[r+"_1m"] = (r != "fable" || strings.TrimSpace(choice.models[r]) != "") && choice.oneM[r]
	}
	input["startup_model"] = strings.TrimSpace(choice.startup)
	input["subagent_model"] = strings.TrimSpace(choice.subagent)
	input["max_context_tokens"] = choice.window
	input["auto_compact_pct"] = choice.pct
	input["disable_auto_compact"] = choice.disable
	return input, choice.changes, nil
}

func claudeCodeWindow(input map[string]any, served []route.ServedModel) int {
	window := claudeWindowMax
	for _, r := range claudeRoles {
		id, _ := input[r].(string)
		if id = bareModel(id); id == "" || claudeCodeDiscovers(id) {
			continue
		}
		i := slices.IndexFunc(served, func(m route.ServedModel) bool { return m.ID == id })
		if i < 0 || served[i].ContextLength == 0 {
			return claudeWindowDefault
		}
		window = min(window, served[i].ContextLength)
	}
	return max(window, claudeWindowDefault)
}

func claudeCodeDiscovers(id string) bool {
	n := strings.ToLower(id)
	return strings.Contains(n, "claude") || strings.Contains(n, "anthropic")
}

func claudeCodePicker(served []route.ServedModel, title func(ext string) string) []map[string]any {
	rows := []map[string]any{}
	for _, m := range usableModels("claude-code", served) {
		if claudeCodeDiscovers(m.ID) || len(rows) >= maxToolModels {
			continue
		}
		label := m.DisplayName
		if label == "" {
			label = m.ID
		}
		rows = append(rows, map[string]any{"model": m.ID, "label": label, "provider": title(m.Extension)})
	}
	return rows
}

func codexConnectModel(m route.ServedModel) connectModel {
	c := connectModel{ID: m.ID, Upstream: m.Upstream, DisplayName: m.DisplayName, Extension: m.Extension}
	if m.Extension == codexExtension {
		return c
	}
	c.Description, c.ContextWindow, c.Reasoning = m.Description, m.ContextLength, server.CodexEfforts(m, false)
	c.InputModalities = []string{"text"}
	if m.AcceptsImages() {
		c.InputModalities = append(c.InputModalities, "image")
	}
	return c
}
