package server

import (
	"bytes"
	"cmp"
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/stdotwork/pluxy/internal/jsonscan"
	"github.com/stdotwork/pluxy/internal/route"
)

const (
	codexOtherPriority      = 1000
	codexOtherInstructions  = "You are Codex, a coding agent running in the Codex CLI on the user's computer. You work in the user's workspace: read files, run commands and edit code with the tools you are given, prefer apply_patch for edits, and say plainly what you did and what you found."
	codexExtendedEffortFrom = 144
	outputLimitField        = "max_output_tokens"
)

var codexEfforts = []string{"none", "minimal", "low", "medium", "high", "xhigh"}

type catalogEntry struct {
	slug     string
	priority int
	raw      json.RawMessage
}

func parseCatalogEntries(body []byte) ([]catalogEntry, bool) {
	var reply struct {
		Models []json.RawMessage `json:"models"`
	}
	if json.Unmarshal(body, &reply) != nil {
		return nil, false
	}
	out := make([]catalogEntry, 0, len(reply.Models))
	for _, raw := range reply.Models {
		var e struct {
			Slug     string `json:"slug"`
			Priority int    `json:"priority"`
		}
		if json.Unmarshal(raw, &e) != nil || e.Slug == "" {
			return nil, false
		}
		out = append(out, catalogEntry{slug: e.Slug, priority: e.Priority, raw: raw})
	}
	return out, true
}

func codexKnowsMaxEffort(version string) bool {
	v := strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(version), "v"), "V")
	if i := strings.IndexAny(v, "-+"); i >= 0 {
		v = v[:i]
	}
	parts := strings.Split(v, ".")
	if len(parts) < 2 {
		return true
	}
	major, errMajor := strconv.Atoi(parts[0])
	minor, errMinor := strconv.Atoi(parts[1])
	if errMajor != nil || errMinor != nil {
		return true
	}
	return major > 0 || minor >= codexExtendedEffortFrom
}

func CodexEfforts(m route.ServedModel, extended bool) []string {
	if m.Capabilities == nil {
		return nil
	}
	allowed := codexEfforts
	if extended {
		allowed = append(slices.Clone(codexEfforts), "max")
	}
	var kept []string
	for _, l := range m.Capabilities.ReasoningLevels {
		l = strings.ToLower(strings.TrimSpace(l))
		if slices.Contains(allowed, l) && !slices.Contains(kept, l) {
			kept = append(kept, l)
		}
	}
	slices.SortStableFunc(kept, func(a, b string) int {
		return cmp.Compare(slices.Index(allowed, a), slices.Index(allowed, b))
	})
	return kept
}

func codexReasoning(m route.ServedModel, extended bool) ([]map[string]string, string) {
	kept := CodexEfforts(m, extended)
	levels := []map[string]string{}
	for _, l := range kept {
		levels = append(levels, map[string]string{"effort": l, "description": l + " reasoning effort"})
	}
	switch {
	case len(kept) == 0:
		return levels, ""
	case slices.Contains(kept, "medium"):
		return levels, "medium"
	}
	return levels, kept[0]
}

func CodexCatalogEntry(m route.ServedModel, extendedEfforts bool, priority int) map[string]any {
	levels, def := codexReasoning(m, extendedEfforts)
	modalities := []string{"text"}
	if m.AcceptsImages() {
		modalities = append(modalities, "image")
	}
	provider := strings.TrimPrefix(m.Extension, "pluxy/")
	entry := map[string]any{
		"slug":                         m.ID,
		"display_name":                 cmp.Or(m.DisplayName, m.ID),
		"description":                  cmp.Or(m.Description, "Served by pluxy from "+provider),
		"supported_reasoning_levels":   levels,
		"shell_type":                   "shell_command",
		"visibility":                   "list",
		"supported_in_api":             true,
		"priority":                     priority,
		"base_instructions":            codexOtherInstructions,
		"truncation_policy":            map[string]any{"mode": "tokens", "limit": 10000},
		"support_verbosity":            false,
		"experimental_supported_tools": []string{},
		"context_window":               cmp.Or(m.ContextLength, defaultMaxInputTokens),
		"input_modalities":             modalities,
		"apply_patch_tool_type":        "freeform",
		"supports_parallel_tool_calls": true,
		"prefer_websockets":            false,
		"use_responses_lite":           false,
		"tool_mode":                    "direct",
		"supports_search_tool":         false,
		"supports_reasoning_summaries": false,
		"service_tiers":                []string{},
		"availability_nux":             nil,
		"upgrade":                      nil,
	}
	if m.MaxOutputTokens > 0 {
		entry[outputLimitField] = m.MaxOutputTokens
	}
	if def != "" {
		entry["default_reasoning_level"] = def
		entry["supports_reasoning_effort_updates"] = false
	}
	return entry
}

func withOutputLimit(raw json.RawMessage, most int) json.RawMessage {
	var entry map[string]json.RawMessage
	if most <= 0 || jsonscan.Unmarshal(raw, &entry) != nil {
		return raw
	}
	if _, ok := entry[outputLimitField]; ok {
		return raw
	}
	entry[outputLimitField] = json.RawMessage(strconv.Itoa(most))
	out, err := jsonscan.Marshal(entry)
	if err != nil {
		return raw
	}
	return out
}

func mergeCodexCatalog(own []catalogEntry, served []route.ServedModel, version string) []byte {
	have := make(map[string]bool, len(own))
	for _, e := range own {
		have[strings.ToLower(e.slug)] = true
	}
	entries := slices.Clone(own)
	longest := make(map[string]int, len(served))
	for _, m := range served {
		longest[strings.ToLower(m.ID)] = m.MaxOutputTokens
	}
	for i := range entries {
		entries[i].raw = withOutputLimit(entries[i].raw, longest[strings.ToLower(entries[i].slug)])
	}
	extended := codexKnowsMaxEffort(version)
	slices.SortStableFunc(entries, func(a, b catalogEntry) int { return cmp.Compare(a.priority, b.priority) })
	next := codexOtherPriority
	for _, m := range served {
		if have[strings.ToLower(m.ID)] || !m.AnswersChat() {
			continue
		}
		have[strings.ToLower(m.ID)] = true
		raw, _ := json.Marshal(CodexCatalogEntry(m, extended, next))
		entries = append(entries, catalogEntry{slug: m.ID, priority: next, raw: raw})
		next++
	}
	models := make([]json.RawMessage, len(entries))
	for i, e := range entries {
		models[i] = e.raw
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(map[string]any{"models": models})
	return bytes.TrimSpace(buf.Bytes())
}

type bufferedReply struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (b *bufferedReply) Header() http.Header { return b.header }

func (b *bufferedReply) WriteHeader(status int) {
	if b.status == 0 {
		b.status = status
	}
}

func (b *bufferedReply) Write(p []byte) (int, error) {
	b.WriteHeader(http.StatusOK)
	return b.body.Write(p)
}

func (b *bufferedReply) forward(w http.ResponseWriter) {
	for k, v := range b.header {
		w.Header()[k] = v
	}
	w.WriteHeader(cmp.Or(b.status, http.StatusOK))
	_, _ = w.Write(b.body.Bytes())
}
