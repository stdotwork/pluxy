package main

import (
	"encoding/json"
	"github.com/stdotwork/pluxy/internal/jsonscan"
	"slices"
	"strings"

	"github.com/stdotwork/pluxy/sdk/format/anthropicmessages"
	"github.com/stdotwork/pluxy/sdk/llm"
)

func serviceOptions(opts anthropicmessages.EncodeOptions, req llm.Request, baseURL string) anthropicmessages.EncodeOptions {
	anthropic := isAnthropicBase(baseURL)
	opts.ServiceTier = anthropic
	opts.FastMode = anthropic || req.SourceFormat() == llm.FormatOpenAIResponses
	opts.WebSearch = anthropic
	opts.CodeExecution = anthropic
	opts.StructuredOutputRules = anthropic
	return opts
}

func buildBodyFor(req llm.Request, s settings, opts anthropicmessages.EncodeOptions) ([]byte, *llm.Translation, error) {
	cacheTTL := s.CacheTTL
	tr := &llm.Translation{To: llm.FormatAnthropicMessages}
	if n := req.Native; n != nil {
		tr.From = n.Format
		if n.Format == llm.FormatAnthropicMessages {
			tr.Passthrough = true
			body := n.Body
			var losses []llm.Loss
			if suf := req.Options.ThinkingSuffix; suf != "" {
				var err error
				if body, losses, _, err = anthropicmessages.ApplyEffortReport(body, req.Model, suf); err != nil {
					return nil, nil, err
				}
			}
			body, err := fixBody(body)
			if err != nil {
				return nil, nil, err
			}
			if s.RebuildMidSystemMessage {
				if body, err = moveSystemMessages(body); err != nil {
					return nil, nil, err
				}
			}
			var foreign, foreignSearch, repaired, fitted, sampling, cached []llm.Loss
			if body, foreign, err = anthropicmessages.DropForeignThinking(body, req.Model); err != nil {
				return nil, nil, err
			}
			if body, foreignSearch, err = anthropicmessages.DropForeignSearch(body, opts.SearchResultOwned); err != nil {
				return nil, nil, err
			}
			if body, repaired, err = anthropicmessages.RepairTurns(body, req.Model); err != nil {
				return nil, nil, err
			}
			if body, fitted, err = anthropicmessages.FitThinking(body, req.Model); err != nil {
				return nil, nil, err
			}
			if body, sampling, err = anthropicmessages.DropRefusedSampling(body, req.Model); err != nil {
				return nil, nil, err
			}
			var upstream []llm.Loss
			if body, upstream, err = fitPassthrough(n.Body, body, req.Model, s.listedOutput); err != nil {
				return nil, nil, err
			}
			if body, cached, err = fitCacheBreakpoints(body, cacheTTL, !anthropicmessages.IsClaudeCode(n.Headers)); err != nil {
				return nil, nil, err
			}
			if s.hourForClaudeCode && anthropicmessages.IsClaudeCode(n.Headers) && n.Headers["x-claude-code-agent-id"] == "" {
				if body, err = hourBreakpoints(body); err != nil {
					return nil, nil, err
				}
			}
			for _, l := range slices.Concat(losses, foreign, foreignSearch, repaired, fitted, sampling, upstream, cached) {
				tr.Losses = llm.AddLoss(tr.Losses, l)
			}
			if err := refuseDrops(req, tr); err != nil {
				return nil, nil, err
			}
			return body, tr, nil
		}
	}
	body, losses, err := anthropicmessages.EncodeRequestWith(req, opts)
	if err != nil {
		return nil, nil, err
	}
	if n, ok := maxOutputTokens(req.Model, s.listedOutput); ok && req.Options.MaxOutputTokens == nil {
		if body, err = setField(body, "max_tokens", n); err != nil {
			return nil, nil, err
		}
	}
	var clamped []llm.Loss
	if body, clamped, err = clampMaxTokens(body, req.Model, s.listedOutput); err != nil {
		return nil, nil, err
	}
	losses = append(losses, clamped...)
	if body, losses, cacheTTL, err = applyClientCache(body, req, losses, cacheTTL); err != nil {
		return nil, nil, err
	}
	if body, err = addCacheBreakpointsTTL(body, cacheTTL); err != nil {
		return nil, nil, err
	}
	if body, err = fixBody(body); err != nil {
		return nil, nil, err
	}
	effort := req.Options.ReasoningEffort
	if s := req.Options.ThinkingSuffix; s != "" {
		effort = s
	}
	var more []llm.Loss
	if effort != "" {
		var applied bool
		body, more, applied, err = anthropicmessages.ApplyEffortReport(body, req.Model, effort)
		if err != nil {
			return nil, nil, err
		}
		if applied {
			losses = slices.DeleteFunc(losses, func(l llm.Loss) bool { return l.Path == "reasoning_effort" })
		}
	}
	var summary, fitted, dropped []llm.Loss
	var carried bool
	if body, summary, carried, err = anthropicmessages.ApplySummary(body, req.Model, req); err != nil {
		return nil, nil, err
	}
	if carried {
		losses = slices.DeleteFunc(losses, func(l llm.Loss) bool { return l.Path == "reasoning" })
	}
	if body, fitted, err = anthropicmessages.FitThinking(body, req.Model); err != nil {
		return nil, nil, err
	}
	if body, dropped, err = anthropicmessages.DropRefusedSampling(body, req.Model); err != nil {
		return nil, nil, err
	}
	var schemas []llm.Loss
	if body, schemas, err = fitTranslated(body, req.Model); err != nil {
		return nil, nil, err
	}
	if body, err = askInterleavedThinking(body); err != nil {
		return nil, nil, err
	}
	for _, l := range slices.Concat(more, summary, fitted, dropped, schemas) {
		losses = llm.AddLoss(losses, l)
	}
	tr.Losses = losses
	if err := refuseDrops(req, tr); err != nil {
		return nil, nil, err
	}
	if s.RebuildMidSystemMessage {
		if body, err = moveSystemMessages(body); err != nil {
			return nil, nil, err
		}
	}
	return body, tr, nil
}

func refuseDrops(req llm.Request, tr *llm.Translation) error {
	if req.DropPolicy == llm.DropReject && tr.Dropped() {
		paths := tr.DroppedPaths()
		return &llm.Error{Code: llm.CodeUnsupported, Scope: llm.ScopeCredential, Retryable: true, Dropped: paths,
			Message: "Anthropic Messages cannot carry parts of this request: " + strings.Join(paths, ", ")}
	}
	return nil
}

func setField(body []byte, key string, v any) ([]byte, error) {
	var m map[string]json.RawMessage
	if err := jsonscan.UnmarshalValid(body, &m); err != nil {
		return nil, err
	}
	raw, err := jsonscan.Marshal(v)
	if err != nil {
		return nil, err
	}
	m[key] = raw
	return jsonscan.Marshal(m)
}
