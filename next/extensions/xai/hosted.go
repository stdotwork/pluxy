package main

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"

	"github.com/stdotwork/pluxy/next/llm"
)

const (
	webSearchType       = "web_search"
	imageGenerationType = "image_generation"
	toolSearchType      = "tool_search"
	webSearchAlias      = "clientfn_web_search"
)

var unsupportedWebSearchFields = []string{"external_web_access", "search_context_size"}

func shapeHostedTools(m map[string]any, model string, tr *llm.Translation, keepWebSearchName bool) *aliasRestorer {
	tools, _ := m["tools"].([]any)
	if len(tools) == 0 {
		return nil
	}
	kept := make([]any, 0, len(tools))
	for i, t := range tools {
		tm, _ := t.(map[string]any)
		switch toolType(t) {
		case toolSearchType:
			tr.Losses = llm.AddLoss(tr.Losses, llm.Loss{Kind: llm.LossDropped, Path: fmt.Sprintf("tools[%d]", i), Detail: "xAI has no tool_search tool"})
			continue
		case imageGenerationType:
			if !supportsImageGeneration(model) {
				tr.Losses = llm.AddLoss(tr.Losses, llm.Loss{Kind: llm.LossDropped, Path: fmt.Sprintf("tools[%d]", i), Detail: fmt.Sprintf("xAI model %q has no image_generation tool", model)})
				continue
			}
		case webSearchType:
			shapeWebSearch(tm, i, tr)
		}
		kept = append(kept, t)
	}
	if len(kept) == 0 {
		delete(m, "tools")
		delete(m, "tool_choice")
		delete(m, "parallel_tool_calls")
		return nil
	}
	m["tools"] = kept
	pruneHostedChoice(m, kept)
	forceHostedChoice(m)
	if keepWebSearchName {
		return nil
	}
	return aliasWebSearchFunction(m)
}

func shapeWebSearch(tool map[string]any, index int, tr *llm.Translation) {
	for _, field := range unsupportedWebSearchFields {
		if _, ok := tool[field]; ok {
			delete(tool, field)
			tr.Losses = llm.AddLoss(tr.Losses, llm.Loss{Kind: llm.LossDropped, Path: fmt.Sprintf("tools[%d].%s", index, field), Detail: "xAI web_search takes no " + field})
		}
	}
	if filters, ok := tool["filters"].(map[string]any); ok {
		if blocked, ok := filters["blocked_domains"]; ok {
			delete(filters, "blocked_domains")
			if _, has := filters["excluded_domains"]; !has {
				filters["excluded_domains"] = blocked
			}
		}
	}
}

func supportsImageGeneration(model string) bool {
	name := strings.ToLower(strings.TrimSpace(model))
	if i := strings.LastIndex(name, "/"); i >= 0 {
		name = name[i+1:]
	}
	rest, ok := strings.CutPrefix(name, "grok-")
	if !ok || rest == "4.20" || strings.HasPrefix(rest, "4.20-") {
		return false
	}
	major, afterMajor := leadingNumber(rest)
	if major < 0 {
		return false
	}
	minor := 0
	if after, ok := strings.CutPrefix(afterMajor, "."); ok {
		if n, _ := leadingNumber(after); n >= 0 {
			minor = n
		}
	}
	return major > 4 || major == 4 && minor >= 6
}

func leadingNumber(s string) (int, string) {
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i == 0 {
		return -1, s
	}
	n, err := strconv.Atoi(s[:i])
	if err != nil {
		return -1, s
	}
	return n, s[i:]
}

func hostedTypesIn(tools []any) map[string]bool {
	have := map[string]bool{}
	for _, t := range tools {
		have[toolType(t)] = true
	}
	return have
}

func pruneHostedChoice(m map[string]any, tools []any) {
	choice, ok := m["tool_choice"].(map[string]any)
	if !ok {
		return
	}
	have := hostedTypesIn(tools)
	orphaned := func(kind string) bool {
		switch kind {
		case webSearchType, imageGenerationType, toolSearchType:
			return !have[kind]
		}
		return false
	}
	kind := textField(choice, "type")
	if orphaned(kind) {
		delete(m, "tool_choice")
		return
	}
	if kind != "allowed_tools" {
		return
	}
	allowed, _ := choice["tools"].([]any)
	var kept []any
	for _, v := range allowed {
		if !orphaned(toolType(v)) {
			kept = append(kept, v)
		}
	}
	switch {
	case len(kept) == len(allowed):
	case len(kept) == 0:
		delete(m, "tool_choice")
	default:
		choice["tools"] = kept
	}
}

func hostedOnly(tools []any, hosted string) []any {
	var only []any
	for _, v := range tools {
		if toolType(v) == hosted {
			only = append(only, v)
		}
	}
	return only
}

func forceHostedChoice(m map[string]any) {
	for _, hosted := range []string{webSearchType, imageGenerationType} {
		choice, ok := m["tool_choice"].(map[string]any)
		if !ok {
			return
		}
		tools, _ := m["tools"].([]any)
		switch textField(choice, "type") {
		case hosted:
			if only := hostedOnly(tools, hosted); len(only) > 0 {
				m["tools"] = only
				m["tool_choice"] = "required"
			}
		case "allowed_tools":
			allowed, _ := choice["tools"].([]any)
			var kept []any
			for _, v := range allowed {
				if toolType(v) != hosted {
					kept = append(kept, v)
				}
			}
			if len(kept) == len(allowed) {
				continue
			}
			if len(kept) > 0 {
				choice["tools"] = kept
				continue
			}
			if only := hostedOnly(tools, hosted); len(only) > 0 {
				m["tools"] = only
				m["tool_choice"] = "required"
				if textField(choice, "mode") == "auto" {
					m["tool_choice"] = "auto"
				}
			}
		}
	}
}

type aliasRestorer struct {
	alias string
}

func aliasWebSearchFunction(m map[string]any) *aliasRestorer {
	tools, _ := m["tools"].([]any)
	declared := false
	for _, t := range tools {
		if tm, ok := t.(map[string]any); ok && toolType(t) == "function" && textField(tm, "name") == webSearchType {
			declared = true
		}
	}
	if !declared {
		return nil
	}
	alias := freeAlias(m, tools)
	for _, t := range tools {
		if tm, ok := t.(map[string]any); ok && toolType(t) == "function" && textField(tm, "name") == webSearchType {
			tm["name"] = alias
		}
	}
	if choice, ok := m["tool_choice"].(map[string]any); ok {
		renameFunctionChoice(choice, alias)
		allowed, _ := choice["tools"].([]any)
		for _, v := range allowed {
			if am, ok := v.(map[string]any); ok {
				renameFunctionChoice(am, alias)
			}
		}
	}
	input, _ := m["input"].([]any)
	for _, v := range input {
		if item, ok := v.(map[string]any); ok && item["type"] == "function_call" && textField(item, "name") == webSearchType && textField(item, "namespace") == "" {
			item["name"] = alias
		}
	}
	return &aliasRestorer{alias: alias}
}

func renameFunctionChoice(choice map[string]any, alias string) {
	if textField(choice, "type") == "function" && textField(choice, "name") == webSearchType && textField(choice, "namespace") == "" {
		choice["name"] = alias
	}
}

func freeAlias(m map[string]any, tools []any) string {
	taken := map[string]bool{}
	for _, t := range tools {
		if tm, ok := t.(map[string]any); ok {
			taken[textField(tm, "name")] = true
		}
	}
	input, _ := m["input"].([]any)
	for _, v := range input {
		if item, ok := v.(map[string]any); ok {
			taken[textField(item, "name")] = true
		}
	}
	alias := webSearchAlias
	for i := 1; taken[alias]; i++ {
		alias = fmt.Sprintf("%s_%d", webSearchAlias, i)
	}
	return alias
}

func (r *aliasRestorer) Transform(ev llm.Event) (llm.Event, error) {
	if ev.Item != nil && ev.Item.Kind == llm.ItemToolCall && ev.Item.Name == r.alias {
		item := *ev.Item
		item.Name = webSearchType
		ev.Item = &item
	}
	if len(ev.Raw) > 0 && bytes.Contains(ev.Raw, []byte(r.alias)) {
		if obj, err := decodeObject(ev.Raw); err == nil && r.restore(obj) {
			if out, err := marshal(obj); err == nil {
				ev.Raw = out
			}
		}
	}
	return ev, nil
}

func (r *aliasRestorer) restore(v any) bool {
	changed := false
	switch x := v.(type) {
	case map[string]any:
		if (x["type"] == "function_call" || x["type"] == "response.function_call_arguments.done") && x["name"] == r.alias {
			x["name"] = webSearchType
			changed = true
		}
		for _, e := range x {
			if r.restore(e) {
				changed = true
			}
		}
	case []any:
		for _, e := range x {
			if r.restore(e) {
				changed = true
			}
		}
	}
	return changed
}
