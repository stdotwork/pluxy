package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/next/format/openairesponses"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/sdk"
)

const codexSummarizationPrompt = "You are performing a CONTEXT CHECKPOINT COMPACTION. Create a handoff summary for another LLM that will resume the task.\n\nInclude:\n- Current progress and key decisions made\n- Important context, constraints, or user preferences\n- What remains to be done (clear next steps)\n- Any critical data, examples, or references needed to continue\n\nBe concise, structured, and focused on helping the next LLM seamlessly continue the work."

const codexSummaryPrefix = "Another language model started to solve this problem and produced a summary of its thinking process. You also have access to the state of the tools that were used by that language model. Use this to build on the work that has already been done and avoid duplicating work. Here is the summary produced by the other language model, use the information in this summary to assist with your own analysis:"

type compactionOut interface {
	StartBody(format, contentType string) error
	Body(chunk string) error
	Finish(f llm.Finish, usage *llm.Usage) error
}

func compact(ctx context.Context, call sdk.Call, out *sdk.Stream) error {
	return compactTo(ctx, call, out)
}

func compactTo(ctx context.Context, call sdk.Call, out compactionOut) error {
	req, err := compactionRequest(call.Request)
	if err != nil {
		return err
	}
	call.Request = req
	var written summary
	if err := generateTo(ctx, call, &written); err != nil {
		return err
	}
	reply, err := written.reply(call.Request.Model, time.Now().Unix())
	if err != nil {
		return err
	}
	if err := out.StartBody(llm.FormatOpenAIResponsesCompact, "application/json"); err != nil {
		return err
	}
	if err := out.Body(string(reply)); err != nil {
		return err
	}
	return out.Finish(llm.Finish{Reason: llm.FinishStop}, written.usage)
}

func compactionRequest(call llm.Request) (llm.Request, error) {
	req, err := openairesponses.ParseRequest(call.Native.Body)
	if err != nil {
		return llm.Request{}, err
	}
	req.Model = call.Model
	req.Stream = false
	req.Native.Headers = call.Native.Headers
	req.Options.ThinkingSuffix = call.Options.ThinkingSuffix
	req.DropPolicy, req.Caller = call.DropPolicy, call.Caller
	req.Options.Stop, req.Options.ResponseFormat = nil, nil
	req.Options.ParallelToolCalls = nil
	req.Options.ToolChoice = &llm.ToolChoice{Mode: llm.ToolChoiceNone}
	req.Items = append(req.Items, llm.Item{
		Type:        llm.ItemTypeMessage,
		Role:        llm.RoleUser,
		TextContent: true,
		Content:     []llm.Part{{Type: llm.PartText, Text: codexSummarizationPrompt}},
	})
	return req, nil
}

type summary struct {
	responseID string
	text       strings.Builder
	finish     *llm.Finish
	usage      *llm.Usage
}

func (s *summary) Send(ev llm.Event) error {
	switch ev.Type {
	case llm.EventResponseStart:
		if ev.Response != nil {
			s.responseID = ev.Response.ID
		}
	case llm.EventTextDelta:
		s.text.WriteString(ev.Delta)
	case llm.EventFinish:
		s.finish, s.usage = ev.Finish, ev.Usage
	}
	return nil
}

func (s *summary) reply(model string, created int64) ([]byte, error) {
	text := s.text.String()
	badFinish := s.finish != nil && s.finish.Reason != llm.FinishStop && !(s.finish.Reason == llm.FinishOther && s.finish.RawReason == "")
	if badFinish || strings.TrimSpace(text) == "" {
		reason := ""
		if s.finish != nil {
			reason = s.finish.RawReason
			if reason == "" {
				reason = s.finish.Reason
			}
		}
		return nil, &llm.Error{
			Code:    llm.CodeUpstream,
			Status:  http.StatusBadGateway,
			Scope:   llm.ScopeRequest,
			Message: fmt.Sprintf("Antigravity wrote no compaction summary (finish_reason %q)", reason),
			Usage:   s.usage,
		}
	}
	id := "resp_" + strings.TrimPrefix(s.responseID, "resp_")
	if s.responseID == "" {
		id = fmt.Sprintf("resp_%d", created)
	}
	var in, cached, out, reasoning int64
	if u := s.usage; u != nil {
		if u.InputTokens != nil {
			in = *u.InputTokens
		}
		if u.CachedInputTokens != nil {
			cached = *u.CachedInputTokens
		}
		if u.OutputTokens != nil {
			out = *u.OutputTokens
		}
		if u.ReasoningTokens != nil {
			reasoning = *u.ReasoningTokens
		}
	}
	return json.Marshal(map[string]any{
		"id":         id,
		"object":     "response.compaction",
		"created_at": created,
		"model":      model,
		"output": []any{map[string]any{
			"type": "message", "role": "user", "status": "completed",
			"content": []any{map[string]any{"type": "input_text", "text": codexSummaryPrefix + "\n" + text}},
		}},
		"usage": map[string]any{
			"input_tokens":          in,
			"input_tokens_details":  map[string]int64{"cached_tokens": cached},
			"output_tokens":         out,
			"output_tokens_details": map[string]int64{"reasoning_tokens": reasoning},
			"total_tokens":          in + out,
		},
	})
}
