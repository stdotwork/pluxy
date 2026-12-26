package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/stdotwork/pluxy/internal/jsonscan"
	"github.com/stdotwork/pluxy/sdk/format/openairesponses"
	"github.com/stdotwork/pluxy/sdk/llm"
)

const interruptedOutput = "Tool call was interrupted before any output was recorded."

var outputTypes = map[string]string{
	"function_call":    "function_call_output",
	"local_shell_call": "function_call_output",
	"custom_tool_call": "custom_tool_call_output",
	"tool_search_call": "tool_search_output",
}

var altOutputTypes = map[string]string{
	"local_shell_call": "local_shell_call_output",
}

func (h *shaper) history() {
	var raws []json.RawMessage
	if jsonscan.Unmarshal(h.m["input"], &raws) != nil {
		return
	}
	objs := make([]map[string]json.RawMessage, len(raws))
	answered := map[string]bool{}
	for i, r := range raws {
		_ = jsonscan.Unmarshal(r, &objs[i])
		typ, _ := str(objs[i]["type"])
		if id, _ := str(objs[i]["call_id"]); id != "" {
			answered[typ+"\x00"+id] = true
		}
	}
	out := make([]json.RawMessage, 0, len(raws))
	edited := false
	for i, r := range raws {
		o := objs[i]
		path := fmt.Sprintf("input[%d]", i)
		typ, _ := str(o["type"])
		switch typ {
		case "item_reference":
			if !h.ws && !h.a.byKey() {
				h.lose(llm.LossDropped, path, "an item_reference, which Codex cannot resolve: it stores no response")
				edited = true
				continue
			}
		case "agent_message":
			if h.a.byKey() {
				break
			}
			if msg, changed := h.agentMessage(o, path); changed {
				edited = true
				if msg == nil {
					continue
				}
				r = msg
			}
		case "reasoning":
			if enc, _ := str(o["encrypted_content"]); enc != "" {
				key := h.owner.key(enc)
				switch {
				case unsendableReasoning(o):
					h.lose(llm.LossDropped, path, "a reasoning item whose ID is over Codex's limit; its encrypted content cannot be read under another ID")
				case h.req.DropPolicy != llm.DropReject && seenReasoning.origin(key) == reasoningRefused:
					h.lose(llm.LossDropped, path, "encrypted reasoning this account refused before (another account or provider made it); sent without it")
					edited = true
					continue
				default:
					h.encryptedReasoning = append(h.encryptedReasoning, sentReasoning{path: path, key: key})
				}
			}
		}
		out = append(out, r)
		if h.a.byKey() {
			continue
		}
		if output := missingOutput(typ, o, answered); output != nil {
			out = append(out, output)
			edited = true
			h.lose(llm.LossApproximated, path, "a tool call with no output, which Codex refuses; sent with an interrupted output")
		}
	}
	if edited {
		h.m["input"] = raw(out)
	}
}

func (h *shaper) lose(kind, path, detail string) {
	h.tr.Losses = llm.AddLoss(h.tr.Losses, llm.Loss{Kind: kind, Path: path, Detail: detail})
}

func missingOutput(typ string, o map[string]json.RawMessage, answered map[string]bool) json.RawMessage {
	outType, ok := outputTypes[typ]
	id, _ := str(o["call_id"])
	if !ok || id == "" || answered[outType+"\x00"+id] {
		return nil
	}
	if alt, ok := altOutputTypes[typ]; ok && answered[alt+"\x00"+id] {
		return nil
	}
	answered[outType+"\x00"+id] = true
	if outType == "tool_search_output" {
		return raw(map[string]any{"type": outType, "call_id": id, "status": "completed", "execution": "client", "tools": []any{}})
	}
	return raw(map[string]any{"type": outType, "call_id": id, "output": interruptedOutput})
}

func unsendableReasoning(o map[string]json.RawMessage) bool {
	typ, _ := str(o["type"])
	id, ok := str(o["id"])
	enc, _ := str(o["encrypted_content"])
	return typ == "reasoning" && ok && enc != "" && utf8.RuneCountInString(id) > itemIDLimit
}

func (h *shaper) agentMessage(o map[string]json.RawMessage, path string) (json.RawMessage, bool) {
	author, _ := str(o["author"])
	recipient, _ := str(o["recipient"])
	var why string
	switch {
	case h.a.siwc:
		why = "an agent_message, which a SIWC account refuses; sent as a user message without its author and recipient"
	case strings.TrimSpace(author) == "" || strings.TrimSpace(recipient) == "":
		why = "an agent_message without its author or recipient, which Codex refuses; sent as a user message"
	default:
		return nil, false
	}
	var parts []json.RawMessage
	if text, ok := str(o["content"]); ok {
		parts = append(parts, raw(map[string]string{"type": "input_text", "text": text}))
	} else {
		var list []json.RawMessage
		_ = jsonscan.Unmarshal(o["content"], &list)
		for j, p := range list {
			var part struct {
				Type string `json:"type"`
			}
			_ = jsonscan.Unmarshal(p, &part)
			if part.Type == "encrypted_content" {
				h.lose(llm.LossDropped, fmt.Sprintf("%s.content[%d]", path, j), "encrypted agent message content, which only the upstream that made it can read")
				continue
			}
			parts = append(parts, p)
		}
	}
	if len(parts) == 0 {
		h.lose(llm.LossDropped, path, "an agent_message with nothing readable in it, which this account cannot take")
		return nil, true
	}
	h.lose(llm.LossApproximated, path, why)
	return raw(map[string]any{"type": "message", "role": "user", "content": parts}), true
}

func foreignReasoning(e *llm.Error) bool {
	if e == nil || e.Status != 400 {
		return false
	}
	if e.ProviderCode == openairesponses.CodeInvalidEncryptedContent {
		return true
	}
	msg := strings.ToLower(e.Message)
	return strings.Contains(msg, "encrypted content") && (strings.Contains(msg, "could not be verified") || strings.Contains(msg, "could not be decrypted"))
}

func readsForeignReasoning(err error) bool {
	var e *llm.Error
	return errors.As(err, &e) && foreignReasoning(e)
}

type sentReasoning struct {
	path string
	key  reasoningKey
}

func (u *upstreamRequest) dropRefusedReasoning() ([]reasoningKey, bool) {
	notMade := func(key reasoningKey) bool { return seenReasoning.origin(key) != reasoningMade }
	if dropped, ok := u.dropReasoning(notMade); ok {
		return dropped, true
	}
	return u.dropReasoning(func(reasoningKey) bool { return true })
}

func (u *upstreamRequest) dropReasoning(drop func(reasoningKey) bool) ([]reasoningKey, bool) {
	var m map[string]json.RawMessage
	var items []json.RawMessage
	if jsonscan.Unmarshal(u.body, &m) != nil || jsonscan.Unmarshal(m["input"], &items) != nil {
		return nil, false
	}
	kept := make([]json.RawMessage, 0, len(items))
	var dropped []reasoningKey
	for _, it := range items {
		var o struct {
			Type             string `json:"type"`
			EncryptedContent string `json:"encrypted_content"`
		}
		if jsonscan.Unmarshal(it, &o) == nil && o.Type == "reasoning" && o.EncryptedContent != "" {
			if key := u.owner.key(o.EncryptedContent); drop(key) {
				dropped = append(dropped, key)
				continue
			}
		}
		kept = append(kept, it)
	}
	if len(dropped) == 0 {
		return nil, false
	}
	m["input"] = raw(kept)
	body, err := jsonscan.Marshal(m)
	if err != nil {
		return nil, false
	}
	u.body = body
	for _, r := range u.encryptedReasoning {
		if slices.Contains(dropped, r.key) {
			u.tr.Losses = llm.AddLoss(u.tr.Losses, llm.Loss{Kind: llm.LossDropped, Path: r.path,
				Detail: "encrypted reasoning this account cannot read (another account or provider made it); sent again without it"})
		}
	}
	return dropped, true
}
