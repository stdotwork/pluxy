package main

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/stdotwork/pluxy/next/llm"
)

const minClaudeThinkingBudget = 1024

var claudeThinkingBudgets = map[string]int{
	"minimal": 512,
	"low":     1024,
	"medium":  8192,
	"high":    24576,
	"xhigh":   32768,
}

type claudeThinkingKind int

const (
	claudeThinkingUnset claudeThinkingKind = iota
	claudeThinkingOff
	claudeThinkingBudget
	claudeThinkingMax
)

func applyClaudeThinking(inner map[string]json.RawMessage, req llm.Request, meta modelMeta, losses []llm.Loss) []llm.Loss {
	if meta.Pulled && !meta.Thinking {
		return losses
	}
	kind, asked := askedClaudeThinking(req, meta)
	switch kind {
	case claudeThinkingUnset:
		return losses
	case claudeThinkingOff:
		return clearClaudeThinkingLosses(losses, req.Origin)
	}

	gen, hasGen := object(inner["generationConfig"])
	outLimit := meta.MaxOutputTokens
	hasMax := false
	if hasGen {
		if n, ok := wholeNumber(gen["maxOutputTokens"]); ok {
			outLimit = int(n)
			hasMax = true
		}
	}
	hasLimit := hasMax || outLimit > 0
	low := max(meta.MinThinkingBudget, minClaudeThinkingBudget)
	high := outLimit - 1
	if hasLimit && high < low {
		losses = dropLoss(losses, "reasoning_effort")
		return llm.AddLoss(losses, llm.Loss{
			Kind:   llm.LossDropped,
			Path:   "reasoning_effort",
			Detail: fmt.Sprintf("output limit %d is too small for %s's minimum thinking budget of %d", outLimit, req.Model, low),
		})
	}

	var sent int
	switch {
	case kind == claudeThinkingMax:
		if hasLimit {
			sent = high
		} else {
			sent = max(claudeThinkingBudgets["xhigh"], low)
		}
	case asked == -1:
		sent = -1
	default:
		sent = max(asked, low)
		if hasLimit {
			sent = min(sent, high)
		}
		if sent != asked {
			detail := fmt.Sprintf("thinking budget %d is below %s's minimum %d; sent as %d", asked, req.Model, low, sent)
			if hasLimit {
				detail = fmt.Sprintf("thinking budget %d is outside %s's range %d..%d; sent as %d", asked, req.Model, low, high, sent)
			}
			losses = llm.AddLoss(losses, llm.Loss{
				Kind:   llm.LossApproximated,
				Path:   "generationConfig.thinkingConfig.thinkingBudget",
				Detail: detail,
			})
		}
	}

	if !hasGen {
		gen = map[string]json.RawMessage{}
	}
	if !hasMax && meta.MaxOutputTokens > 0 {
		gen["maxOutputTokens"], _ = json.Marshal(meta.MaxOutputTokens)
	}
	tc := map[string]any{
		"thinkingBudget":  sent,
		"includeThoughts": claudeIncludeThoughts(req.Origin),
	}
	gen["thinkingConfig"], _ = json.Marshal(tc)
	inner["generationConfig"], _ = json.Marshal(gen)
	return clearClaudeThinkingLosses(losses, req.Origin)
}

func askedClaudeThinking(req llm.Request, meta modelMeta) (claudeThinkingKind, int) {
	if suffix := strings.ToLower(strings.TrimSpace(req.Options.ThinkingSuffix)); suffix != "" {
		if n, ok := llm.ThinkingBudget(suffix); ok {
			switch {
			case n == 0:
				return claudeThinkingOff, 0
			case n == -1:
				return claudeThinkingBudget, -1
			case n > 0:
				return claudeThinkingBudget, n
			default:
				return claudeThinkingUnset, 0
			}
		}
		return claudeThinkingLevel(suffix, meta)
	}
	effort := strings.ToLower(strings.TrimSpace(req.Options.ReasoningEffort))
	if effort != "" && effort != "none" {
		if budget, ok := anthropicThinkingBudget(req.Origin); ok {
			return claudeThinkingBudget, budget
		}
	}
	return claudeThinkingLevel(effort, meta)
}

func claudeThinkingLevel(effort string, meta modelMeta) (claudeThinkingKind, int) {
	switch effort {
	case "":
		return claudeThinkingUnset, 0
	case "none":
		return claudeThinkingOff, 0
	case "max":
		return claudeThinkingMax, 0
	case "auto":
		if meta.ThinkingBudget != 0 {
			return claudeThinkingBudget, meta.ThinkingBudget
		}
		return claudeThinkingBudget, -1
	default:
		if b, ok := claudeThinkingBudgets[effort]; ok {
			return claudeThinkingBudget, b
		}
		return claudeThinkingUnset, 0
	}
}

func anthropicThinking(o *llm.Origin) map[string]json.RawMessage {
	if o == nil || o.Format != llm.FormatAnthropicMessages {
		return nil
	}
	top, ok := object(o.Raw)
	if !ok {
		return nil
	}
	th, ok := object(top["thinking"])
	if !ok {
		return nil
	}
	return th
}

func anthropicThinkingBudget(o *llm.Origin) (int, bool) {
	th := anthropicThinking(o)
	raw, ok := th["budget_tokens"]
	if !ok {
		return 0, false
	}
	var n int
	if json.Unmarshal(raw, &n) != nil || n <= 0 {
		return 0, false
	}
	return n, true
}

func claudeIncludeThoughts(o *llm.Origin) bool {
	th := anthropicThinking(o)
	if display, ok := stringOf(th["display"]); ok && strings.EqualFold(strings.TrimSpace(display), "omitted") {
		return false
	}
	return true
}

func clearClaudeThinkingLosses(losses []llm.Loss, o *llm.Origin) []llm.Loss {
	losses = dropLoss(losses, "reasoning_effort")
	if anthropicThinkingHandled(o) {
		losses = dropLoss(losses, "thinking")
	}
	return losses
}

func anthropicThinkingHandled(o *llm.Origin) bool {
	th := anthropicThinking(o)
	if len(th) == 0 {
		return false
	}
	for k := range th {
		if k != "budget_tokens" && k != "display" {
			return false
		}
	}
	return true
}
