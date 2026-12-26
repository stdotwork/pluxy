package geminigenerate

import (
	"encoding/json"

	"github.com/stdotwork/pluxy/sdk/format/internal/toolargs"
	"github.com/stdotwork/pluxy/sdk/llm"
)

// ReplyTools gives the calls of a translated reply back as the client declared its tools: under the
// client's names, with arguments that fit the client's schemas where what the model meant is certain.
type ReplyTools struct {
	names   map[string]string
	schemas map[string]json.RawMessage
	calls   map[callKey]*toolargs.Stream
}

type callKey struct{ candidate, item int }

// NewReplyTools returns nil, which changes nothing, for a reply that is not translated.
func NewReplyTools(req llm.Request, tr *llm.Translation) *ReplyTools {
	if tr != nil && tr.Passthrough {
		return nil
	}
	r := &ReplyTools{names: map[string]string{}, schemas: map[string]json.RawMessage{}, calls: map[callKey]*toolargs.Stream{}}
	for from, to := range ToolNames(req) {
		r.names[to] = from
	}
	for _, t := range FunctionTools(req) {
		if t.Type != llm.ToolNative && len(t.Parameters) > 0 {
			r.schemas[t.Name] = t.Parameters
		}
	}
	return r
}

// Restore returns the events to send for ev.
func (r *ReplyTools) Restore(ev llm.Event) []llm.Event {
	if r == nil {
		return []llm.Event{ev}
	}
	switch ev.Type {
	case llm.EventItemStart:
		if ev.Item == nil || ev.Item.Kind != llm.ItemToolCall {
			break
		}
		item := *ev.Item
		item.Name = r.begin(callKey{0, ev.Index}, item.Name)
		ev.Item = &item
	case llm.EventToolInputDelta:
		call := r.calls[callKey{0, ev.Index}]
		if call == nil {
			break
		}
		if ev.Delta = call.Write(ev.Delta); ev.Delta == "" {
			return []llm.Event{{Type: llm.EventNative, Raw: ev.Raw}}
		}
	case llm.EventItemEnd:
		if held := r.end(callKey{0, ev.Index}); held != "" {
			return []llm.Event{{Type: llm.EventToolInputDelta, Index: ev.Index, Delta: held}, ev}
		}
	case llm.EventCandidate:
		if ev.Candidate != nil && ev.Candidate.Index > 0 {
			return r.candidate(ev)
		}
	}
	return []llm.Event{ev}
}

func (r *ReplyTools) candidate(ev llm.Event) []llm.Event {
	c := *ev.Candidate
	key := callKey{c.Index, c.Item}
	ev.Candidate = &c
	switch c.Kind {
	case llm.CandidateToolCallStart:
		c.Name = r.begin(key, c.Name)
	case llm.CandidateToolInputDelta:
		call := r.calls[key]
		if call == nil {
			break
		}
		if c.Delta = call.Write(c.Delta); c.Delta == "" {
			return []llm.Event{{Type: llm.EventNative, Raw: ev.Raw}}
		}
	case llm.CandidateToolCallEnd:
		if held := r.end(key); held != "" {
			rest := llm.Event{Type: llm.EventCandidate, Candidate: &llm.CandidateEvent{Index: c.Index, Kind: llm.CandidateToolInputDelta, Item: c.Item, Delta: held}}
			return []llm.Event{rest, ev}
		}
	}
	return []llm.Event{ev}
}

func (r *ReplyTools) begin(key callKey, sent string) string {
	name := sent
	if client, ok := r.names[sent]; ok {
		name = client
	}
	if schema := r.schemas[name]; schema != nil {
		r.calls[key] = toolargs.NewStream(toolargs.Parse(schema))
	}
	return name
}

func (r *ReplyTools) end(key callKey) string {
	call := r.calls[key]
	if call == nil {
		return ""
	}
	delete(r.calls, key)
	return call.Close()
}
