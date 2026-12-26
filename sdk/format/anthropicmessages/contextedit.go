package anthropicmessages

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"

	"github.com/stdotwork/pluxy/internal/jsonscan"
	"github.com/stdotwork/pluxy/internal/tokenest"
	"github.com/stdotwork/pluxy/sdk/llm"
)

const (
	clearToolUsesType     = "clear_tool_uses_20250919"
	defaultTriggerTokens  = 100000
	defaultKeepUses       = 3
	clearedToolResultText = "[tool result removed]"
)

func ApplyContextEditing(req llm.Request) (llm.Request, json.RawMessage) {
	n := req.Native
	if n == nil || n.Format != format || len(n.Body) == 0 {
		return req, nil
	}
	edited, management, changed := contextEditPlan(n.Body)
	if !changed {
		return req, nil
	}
	parsed, err := ParseRequest(edited)
	if err != nil {
		return req, nil
	}
	native := *parsed.Native
	if len(n.Headers) > 0 {
		native.Headers = maps.Clone(n.Headers)
	}
	native.Parsed = native.Body
	parsed.Native = &native
	parsed.Options = req.Options
	parsed.DropPolicy = req.DropPolicy
	parsed.Caller = req.Caller
	parsed.MayMoveOn = req.MayMoveOn
	parsed.StreamUsage = req.StreamUsage
	return parsed, management
}

type clearSpec struct {
	triggerTokens   *int
	triggerUses     *int
	keep            int
	clearAtLeast    *int
	exclude         map[string]struct{}
	clearAllInputs  bool
	clearInputNames map[string]struct{}
}

type appliedEdit struct {
	Type               string `json:"type"`
	ClearedToolUses    int    `json:"cleared_tool_uses"`
	ClearedInputTokens int64  `json:"cleared_input_tokens"`
}

func contextEditPlan(body []byte) (edited []byte, management json.RawMessage, changed bool) {
	if !jsonscan.MayHaveMember(body, "context_management") || !bytes.Contains(body, []byte(`"context_management"`)) {
		return body, nil, false
	}
	specs := clearToolUseSpecs(body)
	if len(specs) == 0 {
		return body, nil, false
	}
	cur := body
	var applied []appliedEdit
	for _, spec := range specs {
		next, uses, freed, did := applyClearToolUses(cur, spec)
		if !did {
			continue
		}
		applied = append(applied, appliedEdit{Type: clearToolUsesType, ClearedToolUses: uses, ClearedInputTokens: freed})
		cur = next
		changed = true
	}
	if len(applied) == 0 {
		return body, nil, false
	}
	raw, err := json.Marshal(struct {
		Applied []appliedEdit `json:"applied_edits"`
	}{applied})
	if err != nil {
		return body, nil, false
	}
	return cur, raw, changed
}

type rawEdit struct {
	Type            string          `json:"type"`
	Trigger         json.RawMessage `json:"trigger"`
	Keep            json.RawMessage `json:"keep"`
	ClearAtLeast    json.RawMessage `json:"clear_at_least"`
	ExcludeTools    []string        `json:"exclude_tools"`
	ClearToolInputs json.RawMessage `json:"clear_tool_inputs"`
}

func clearToolUseSpecs(body []byte) []clearSpec {
	var top struct {
		ContextManagement *struct {
			Edits []json.RawMessage `json:"edits"`
		} `json:"context_management"`
	}
	if json.Unmarshal(body, &top) != nil || top.ContextManagement == nil {
		return nil
	}
	var specs []clearSpec
	for _, raw := range top.ContextManagement.Edits {
		var e rawEdit
		if json.Unmarshal(raw, &e) != nil || e.Type != clearToolUsesType {
			continue
		}
		specs = append(specs, specOf(e))
	}
	return specs
}

func specOf(e rawEdit) clearSpec {
	s := clearSpec{keep: defaultKeepUses, exclude: nameSet(e.ExcludeTools)}
	tokens := defaultTriggerTokens
	s.triggerTokens = &tokens
	if typ, value, ok := countedValue(e.Trigger); ok {
		switch typ {
		case "input_tokens":
			s.triggerTokens = &value
		case "tool_uses":
			s.triggerTokens = nil
			s.triggerUses = &value
		}
	}
	if typ, value, ok := countedValue(e.Keep); ok && typ == "tool_uses" {
		s.keep = value
	}
	if typ, value, ok := countedValue(e.ClearAtLeast); ok && typ == "input_tokens" {
		s.clearAtLeast = &value
	}
	s.clearAllInputs, s.clearInputNames = inputClear(e.ClearToolInputs)
	return s
}

type counted struct {
	Type  string `json:"type"`
	Value *int   `json:"value"`
}

func countedValue(raw json.RawMessage) (string, int, bool) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return "", 0, false
	}
	var c counted
	if json.Unmarshal(raw, &c) != nil || c.Value == nil || *c.Value < 0 {
		return "", 0, false
	}
	return c.Type, *c.Value, true
}

func inputClear(raw json.RawMessage) (bool, map[string]struct{}) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return false, nil
	}
	var all bool
	if json.Unmarshal(raw, &all) == nil {
		return all, nil
	}
	var list []string
	if json.Unmarshal(raw, &list) != nil {
		return false, nil
	}
	return false, nameSet(list)
}

func nameSet(names []string) map[string]struct{} {
	if len(names) == 0 {
		return nil
	}
	m := make(map[string]struct{}, len(names))
	for _, n := range names {
		m[n] = struct{}{}
	}
	return m
}

func named(m map[string]struct{}, name string) bool {
	_, ok := m[name]
	return ok
}

func applyClearToolUses(body []byte, spec clearSpec) ([]byte, int, int64, bool) {
	before := estimateBody(body)
	if spec.triggerTokens != nil && before <= int64(*spec.triggerTokens) {
		return body, 0, 0, false
	}
	t, top, err := decodeTranscript(body)
	if err != nil {
		return body, 0, 0, false
	}
	countable := t.countableUses()
	if spec.triggerUses != nil && len(countable) <= *spec.triggerUses {
		return body, 0, 0, false
	}
	if t.clearOlder(countable, spec) == 0 {
		return body, 0, 0, false
	}
	next, err := t.marshalInto(top)
	if err != nil {
		return body, 0, 0, false
	}
	saved := before - estimateBody(next)
	if spec.clearAtLeast != nil && saved < int64(*spec.clearAtLeast) {
		return body, 0, 0, false
	}
	if saved < 0 {
		saved = 0
	}
	return next, t.cleared, saved, true
}

func estimateBody(body []byte) int64 {
	req, err := ParseRequest(body)
	if err != nil {
		return 0
	}
	return tokenest.Request(req)
}

type toolRef struct{ mi, bi int }

type toolUse struct {
	name    string
	call    *toolRef
	results []toolRef
	running bool
}

type transcript struct {
	messages []editMessage
	cleared  int
}

type editMessage struct {
	fields   map[string]json.RawMessage
	blocks   []map[string]json.RawMessage
	blocksOK bool
}

func decodeTranscript(body []byte) (*transcript, map[string]json.RawMessage, error) {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(body, &top); err != nil || top == nil {
		if err == nil {
			err = fmt.Errorf("messages")
		}
		return nil, nil, err
	}
	var raws []json.RawMessage
	if json.Unmarshal(top["messages"], &raws) != nil {
		return nil, nil, fmt.Errorf("messages")
	}
	t := &transcript{messages: make([]editMessage, len(raws))}
	for i, raw := range raws {
		var fields map[string]json.RawMessage
		if json.Unmarshal(raw, &fields) != nil || fields == nil {
			return nil, nil, fmt.Errorf("messages")
		}
		m := editMessage{fields: fields}
		var blocks []json.RawMessage
		if json.Unmarshal(fields["content"], &blocks) == nil {
			m.blocksOK = true
			m.blocks = make([]map[string]json.RawMessage, len(blocks))
			for j, b := range blocks {
				var bm map[string]json.RawMessage
				if json.Unmarshal(b, &bm) != nil || bm == nil {
					return nil, nil, fmt.Errorf("messages")
				}
				m.blocks[j] = bm
			}
		}
		t.messages[i] = m
	}
	return t, top, nil
}

func (t *transcript) countableUses() []*toolUse {
	var out []*toolUse
	byID := map[string]*toolUse{}
	for mi, m := range t.messages {
		if !m.blocksOK {
			continue
		}
		for bi := range m.blocks {
			b := m.blocks[bi]
			typ, _ := jsonString(b["type"])
			switch typ {
			case "tool_use":
				id, _ := jsonString(b["id"])
				name, _ := jsonString(b["name"])
				if id == "" || name == "" {
					continue
				}
				if u, ok := byID[id]; ok {
					if u.call == nil {
						u.call = &toolRef{mi, bi}
						u.name = name
					}
					continue
				}
				u := &toolUse{name: name, call: &toolRef{mi, bi}}
				byID[id] = u
				out = append(out, u)
			case "tool_result":
				id, _ := jsonString(b["tool_use_id"])
				u := byID[id]
				if u == nil {
					u = &toolUse{}
					if id != "" {
						byID[id] = u
					}
					out = append(out, u)
				}
				u.results = append(u.results, toolRef{mi, bi})
				if status, ok := jsonString(b["status"]); ok && status == "running" {
					u.running = true
				}
			}
		}
	}
	countable := make([]*toolUse, 0, len(out))
	for _, u := range out {
		if !u.running {
			countable = append(countable, u)
		}
	}
	return countable
}

func (t *transcript) clearOlder(countable []*toolUse, spec clearSpec) int {
	protect := spec.keep
	if protect > len(countable) {
		protect = len(countable)
	}
	cutoff := len(countable) - protect
	cleared := 0
	placeholder := jsonStringValue(clearedToolResultText)
	for i, u := range countable {
		if i >= cutoff || named(spec.exclude, u.name) {
			continue
		}
		touched := false
		for _, r := range u.results {
			t.messages[r.mi].blocks[r.bi]["content"] = placeholder
			touched = true
		}
		if u.call != nil && (spec.clearAllInputs || named(spec.clearInputNames, u.name)) {
			t.messages[u.call.mi].blocks[u.call.bi]["input"] = json.RawMessage(`{}`)
			touched = true
		}
		if touched {
			cleared++
		}
	}
	t.cleared = cleared
	return cleared
}

func (t *transcript) marshalInto(top map[string]json.RawMessage) ([]byte, error) {
	raws := make([]json.RawMessage, len(t.messages))
	for i, m := range t.messages {
		if m.blocksOK {
			blocks := make([]json.RawMessage, len(m.blocks))
			for j, b := range m.blocks {
				raw, err := json.Marshal(b)
				if err != nil {
					return nil, err
				}
				blocks[j] = raw
			}
			content, err := json.Marshal(blocks)
			if err != nil {
				return nil, err
			}
			m.fields["content"] = content
		}
		raw, err := json.Marshal(m.fields)
		if err != nil {
			return nil, err
		}
		raws[i] = raw
	}
	messages, err := json.Marshal(raws)
	if err != nil {
		return nil, err
	}
	top["messages"] = messages
	delete(top, "context_management")
	return json.Marshal(top)
}

func jsonString(raw json.RawMessage) (string, bool) {
	if len(raw) == 0 || raw[0] != '"' {
		return "", false
	}
	var s string
	if json.Unmarshal(raw, &s) != nil {
		return "", false
	}
	return s, true
}

func jsonStringValue(s string) json.RawMessage {
	b, err := json.Marshal(s)
	if err != nil {
		return json.RawMessage(`""`)
	}
	return b
}
