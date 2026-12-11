package openairesponses

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"strings"

	"github.com/stdotwork/pluxy/next/internal/jsonscan"
	"github.com/stdotwork/pluxy/next/llm"
)

const (
	compactionTrigger     = "compaction_trigger"
	compactionTokenPrefix = "pluxy.compaction.v1:"
	ownCompactionPrefix   = "cmp_pluxy_"
)

// CompactionTurn reports whether req is a Responses request that asks for a compaction in the
// same call as a turn (the Codex CLI's remote compaction v2: its last input item is a
// compaction_trigger). It returns that request as the call to /v1/responses/compact it stands
// for: the same body without the trigger.
func CompactionTurn(req llm.Request) (llm.Request, bool) {
	if req.Native == nil || req.Native.Format != format {
		return req, false
	}
	members, ok := jsonscan.Object(req.Native.Body)
	if !ok {
		return req, false
	}
	var input []byte
	for _, m := range members {
		if inputMember(m.Key) {
			input = m.Value
		}
	}
	var list []json.RawMessage
	if json.Unmarshal(input, &list) != nil || len(list) == 0 || itemOf(list[len(list)-1]).Type != compactionTrigger {
		return req, false
	}
	body, err := withInput(req.Native.Body, list[:len(list)-1])
	if err != nil {
		return req, false
	}
	native := *req.Native
	native.Format, native.Body = llm.FormatOpenAIResponsesCompact, body
	req.Native, req.Stream = &native, false
	return req, true
}

// CompactionTurnEvents turns the reply of a /v1/responses/compact call into the reply of the
// compaction turn it stood for: a Response whose one output item is a compaction item. A reply
// that holds no compaction item but a summary message, as every account that compacts by
// summarizing writes, gets a compaction item that carries that summary; ParseRequest gives it back
// as a user message when the client sends the item in a later request. stream is whether the
// client asked for a stream.
func CompactionTurnEvents(reply []byte, stream bool) ([]llm.Event, error) {
	var r struct {
		ID        string            `json:"id"`
		CreatedAt int64             `json:"created_at"`
		Model     string            `json:"model"`
		Output    []json.RawMessage `json:"output"`
		Usage     json.RawMessage   `json:"usage"`
	}
	if err := json.Unmarshal(reply, &r); err != nil {
		return nil, malformed("upstream sent a malformed compaction reply", reply)
	}
	item, err := compactionItem(r.Output)
	if err != nil {
		return nil, err
	}
	if r.ID == "" {
		r.ID = randID("resp_")
	}
	response := func(status string, output []json.RawMessage) obj {
		o := obj{"id": r.ID, "object": "response", "created_at": r.CreatedAt, "status": status, "model": r.Model, "output": output}
		if status == "completed" && len(r.Usage) > 0 {
			o["usage"] = r.Usage
		}
		return o
	}
	if !stream {
		body, err := json.Marshal(response("completed", []json.RawMessage{item}))
		if err != nil {
			return nil, err
		}
		return DecodeResponse(body)
	}
	dec := NewStreamDecoder()
	var events []llm.Event
	for _, frame := range []obj{
		{"type": "response.created", "response": response("in_progress", []json.RawMessage{})},
		{"type": "response.output_item.done", "output_index": 0, "item": item},
		{"type": "response.completed", "response": response("completed", []json.RawMessage{item})},
	} {
		data, err := json.Marshal(frame)
		if err != nil {
			return nil, err
		}
		out, err := dec.Decode(data)
		if err != nil {
			return nil, err
		}
		events = append(events, out...)
	}
	return events, nil
}

func compactionItem(output []json.RawMessage) (json.RawMessage, error) {
	var summary strings.Builder
	for _, raw := range output {
		switch typ := itemOf(raw).Type; {
		case isCompaction(typ):
			return raw, nil
		case typ == "message":
			summary.WriteString(messageText(raw))
		}
	}
	if strings.TrimSpace(summary.String()) == "" {
		return nil, &llm.Error{Code: llm.CodeUpstream, Scope: llm.ScopeRequest, Message: "the compaction reply holds no summary"}
	}
	return json.Marshal(obj{
		"id":                randID(ownCompactionPrefix),
		"type":              "compaction",
		"encrypted_content": compactionTokenPrefix + base64.StdEncoding.EncodeToString([]byte(summary.String())),
	})
}

func messageText(raw json.RawMessage) string {
	var m struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	_ = json.Unmarshal(raw, &m)
	var b strings.Builder
	for _, c := range m.Content {
		if c.Type == "input_text" || c.Type == "output_text" {
			b.WriteString(c.Text)
		}
	}
	return b.String()
}

func mayHoldOwnCompaction(raw []byte) bool {
	return bytes.Contains(raw, []byte(compactionTokenPrefix))
}

func replayCompaction(raw json.RawMessage) (json.RawMessage, bool) {
	var item struct {
		Type    string `json:"type"`
		Content string `json:"encrypted_content"`
	}
	if json.Unmarshal(raw, &item) != nil || !isCompaction(item.Type) || !strings.HasPrefix(item.Content, compactionTokenPrefix) {
		return nil, false
	}
	text, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(item.Content, compactionTokenPrefix))
	if err != nil {
		return nil, false
	}
	msg, err := json.Marshal(obj{"type": "message", "role": llm.RoleUser,
		"content": []obj{{"type": "input_text", "text": string(text)}}})
	if err != nil {
		return nil, false
	}
	return msg, true
}
