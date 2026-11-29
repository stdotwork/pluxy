package geminigenerate

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
)

type chunkMerger struct {
	top   map[string]json.RawMessage
	cands map[int]*mergedCandidate
}

type mergedCandidate struct {
	fields    map[string]json.RawMessage
	role      json.RawMessage
	content   bool
	parts     []*mergedPart
	citations []json.RawMessage
	logprobs  int
}

type mergedPart struct {
	raw       json.RawMessage
	plain     bool
	thought   bool
	text      strings.Builder
	signature json.RawMessage
}

func (m *chunkMerger) add(chunk json.RawMessage) {
	if m.top == nil {
		m.top, m.cands = map[string]json.RawMessage{}, map[int]*mergedCandidate{}
	}
	fields := object(chunk)
	for k, v := range fields {
		if k != "candidates" && !isNull(v) {
			m.top[k] = v
		}
	}
	var list []json.RawMessage
	if isNull(fields["candidates"]) || json.Unmarshal(fields["candidates"], &list) != nil {
		return
	}
	for pos, raw := range list {
		cf := object(raw)
		if cf == nil {
			continue
		}
		idx := pos
		if v := cf["index"]; !isNull(v) {
			_ = json.Unmarshal(v, &idx)
		}
		c := m.cands[idx]
		if c == nil {
			c = &mergedCandidate{fields: map[string]json.RawMessage{}}
			m.cands[idx] = c
		}
		for k, v := range cf {
			if isNull(v) {
				continue
			}
			switch k {
			case "index":
			case "content":
				c.addContent(v)
			case "citationMetadata":
				var cm struct {
					Citations []json.RawMessage `json:"citations"`
				}
				if json.Unmarshal(v, &cm) == nil {
					c.citations = append(c.citations, cm.Citations...)
				}
			case "logprobsResult":
				c.logprobs++
				c.fields[k] = v
			default:
				c.fields[k] = v
			}
		}
	}
}

func (c *mergedCandidate) addContent(raw json.RawMessage) {
	cm := object(raw)
	if cm == nil {
		return
	}
	c.content = true
	if r := cm["role"]; !isNull(r) {
		c.role = r
	}
	var parts []json.RawMessage
	if isNull(cm["parts"]) || json.Unmarshal(cm["parts"], &parts) != nil {
		return
	}
	for _, p := range parts {
		c.addPart(p)
	}
}

func (c *mergedCandidate) addPart(raw json.RawMessage) {
	pm := object(raw)
	var text string
	plain := pm != nil && json.Unmarshal(pm["text"], &text) == nil
	var thought bool
	for k, v := range pm {
		switch k {
		case "text", "thoughtSignature":
		case "thought":
			plain = plain && json.Unmarshal(v, &thought) == nil
		default:
			plain = false
		}
	}
	signature := pm["thoughtSignature"]
	if isNull(signature) {
		signature = nil
	}
	if !plain {
		c.parts = append(c.parts, &mergedPart{raw: raw})
		return
	}
	if n := len(c.parts); n > 0 {
		if last := c.parts[n-1]; last.plain && last.thought == thought && (last.signature == nil || signature == nil) {
			last.text.WriteString(text)
			if signature != nil {
				last.signature = signature
			}
			return
		}
	}
	p := &mergedPart{plain: true, thought: thought, signature: signature}
	p.text.WriteString(text)
	c.parts = append(c.parts, p)
}

func (p *mergedPart) value() any {
	if !p.plain {
		return p.raw
	}
	out := obj{"text": p.text.String()}
	if p.thought {
		out["thought"] = true
	}
	if p.signature != nil {
		out["thoughtSignature"] = p.signature
	}
	return out
}

func (p *mergedPart) empty() bool { return p.plain && p.text.Len() == 0 && p.signature == nil }

func (m *chunkMerger) response(b *builder) ([]byte, error) {
	out := obj{}
	for k, v := range m.top {
		out[k] = v
	}
	if len(m.cands) == 0 {
		return json.Marshal(out)
	}
	cands := []any{}
	for _, idx := range slices.Sorted(maps.Keys(m.cands)) {
		c := m.cands[idx]
		cand := obj{}
		for k, v := range c.fields {
			cand[k] = v
		}
		cand["index"] = idx
		if c.content {
			parts := []any{}
			for _, p := range c.parts {
				if !p.empty() {
					parts = append(parts, p.value())
				}
			}
			if len(parts) == 0 && len(c.parts) > 0 {
				parts = append(parts, c.parts[0].value())
			}
			content := obj{"parts": parts}
			if c.role != nil {
				content["role"] = c.role
			}
			cand["content"] = content
		}
		if len(c.citations) > 0 {
			cand["citationMetadata"] = obj{"citations": c.citations}
		}
		if c.logprobs > 1 {
			b.lose(fmt.Sprintf("candidates[%d].logprobsResult", idx), "the log probabilities of every streamed chunk but the last, which one GenerateContentResponse has no place for")
		}
		cands = append(cands, cand)
	}
	out["candidates"] = cands
	return json.Marshal(out)
}
