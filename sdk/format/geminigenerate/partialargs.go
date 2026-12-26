package geminigenerate

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/stdotwork/pluxy/sdk/llm"
)

// openCall is a function call whose arguments Vertex AI is still sending, in the pieces of partialArgs.
type openCall struct {
	id, name string
	item     int
	args     argWriter
}

type functionCall struct {
	ID           string                       `json:"id"`
	Name         string                       `json:"name"`
	Args         json.RawMessage              `json:"args"`
	PartialArgs  []map[string]json.RawMessage `json:"partialArgs"`
	WillContinue bool                         `json:"willContinue"`
}

func functionCallOf(fields map[string]json.RawMessage) functionCall {
	var fc functionCall
	b, _ := json.Marshal(fields)
	_ = json.Unmarshal(b, &fc)
	fc.Args = fields["args"]
	return fc
}

func (fc functionCall) empty() bool {
	return fc.Name == "" && fc.ID == "" && len(fc.PartialArgs) == 0 && (isNull(fc.Args) || string(fc.Args) == "{}")
}

func (fc functionCall) goesOn() bool {
	if n := len(fc.PartialArgs); n > 0 && string(fc.PartialArgs[n-1]["willContinue"]) == "true" {
		return true
	}
	return fc.WillContinue
}

func (fc functionCall) whole() (string, bool) {
	var buf bytes.Buffer
	given := !isNull(fc.Args) && json.Compact(&buf, fc.Args) == nil
	if len(fc.PartialArgs) > 0 || fc.WillContinue && (!given || buf.String() == "{}") {
		return "", false
	}
	if !given {
		return "{}", true
	}
	return buf.String(), true
}

// callEvents writes one candidate's calls: the first has items of the reply, the others events of their own.
type callEvents struct {
	start func(fc functionCall, out []llm.Event) (int, []llm.Event)
	delta func(item int, text string) llm.Event
	end   func(item int) llm.Event
}

func (d *StreamDecoder) callID(fc functionCall, place string) string {
	if fc.ID != "" {
		return fc.ID
	}
	if d.idPrefix == "" {
		d.idPrefix = callIDPrefix(d.responseID)
	}
	return "call_" + d.idPrefix + "_" + place
}

func (d *StreamDecoder) firstCalls() callEvents {
	return callEvents{
		start: func(fc functionCall, out []llm.Event) (int, []llm.Event) {
			return d.open(llm.ItemToolCall, out, llm.ItemStart{CallID: d.callID(fc, strconv.Itoa(d.next)), Name: fc.Name})
		},
		delta: func(item int, text string) llm.Event {
			return llm.Event{Type: llm.EventToolInputDelta, Index: item, Delta: text}
		},
		end: func(item int) llm.Event { return llm.Event{Type: llm.EventItemEnd, Index: item} },
	}
}

func (d *StreamDecoder) candidateCalls(idx int, cs *candState) callEvents {
	event := func(ev llm.CandidateEvent) llm.Event {
		ev.Index = idx
		return llm.Event{Type: llm.EventCandidate, Candidate: &ev}
	}
	return callEvents{
		start: func(fc functionCall, out []llm.Event) (int, []llm.Event) {
			item := cs.nextItem
			cs.nextItem++
			id := d.callID(fc, fmt.Sprintf("c%d_%d", idx, item))
			return item, append(out, event(llm.CandidateEvent{Kind: llm.CandidateToolCallStart, Item: item, CallID: id, Name: fc.Name}))
		},
		delta: func(item int, text string) llm.Event {
			return event(llm.CandidateEvent{Kind: llm.CandidateToolInputDelta, Item: item, Delta: text})
		},
		end: func(item int) llm.Event { return event(llm.CandidateEvent{Kind: llm.CandidateToolCallEnd, Item: item}) },
	}
}

func (d *StreamDecoder) takeCall(open **openCall, fc functionCall, to callEvents, out []llm.Event) []llm.Event {
	if !(*open).continues(fc) {
		out = d.endCall(open, true, to, out)
		var item int
		item, out = to.start(fc, out)
		if args, ok := fc.whole(); ok {
			return append(out, to.delta(item, args), to.end(item))
		}
		*open = &openCall{id: fc.ID, name: fc.Name, item: item}
	}
	o := *open
	if text := o.args.add(fc.PartialArgs); text != "" {
		out = append(out, to.delta(o.item, text))
	}
	if o.args.broken != "" && d.brokenCall == nil {
		d.brokenCall = &llm.Error{Code: llm.CodeUpstream, Scope: llm.ScopeRequest,
			Message: "Vertex AI streamed the arguments of " + strconv.Quote(o.name) + " in a way pluxy cannot put together: " + o.args.broken}
	}
	if !fc.goesOn() {
		out = d.endCall(open, true, to, out)
	}
	return out
}

// endCall leaves the arguments unfinished when the reply was cut off in them, so that no client runs
// the call with half a file.
func (d *StreamDecoder) endCall(open **openCall, complete bool, to callEvents, out []llm.Event) []llm.Event {
	o := *open
	if o == nil {
		return out
	}
	*open = nil
	if complete && o.args.broken == "" {
		out = append(out, to.delta(o.item, o.args.end()))
	}
	return append(out, to.end(o.item))
}

func (o *openCall) continues(fc functionCall) bool {
	switch {
	case o == nil:
		return false
	case fc.ID != "" && o.id != "":
		return fc.ID == o.id
	}
	return fc.Name == "" || fc.Name == o.name && len(fc.PartialArgs) > 0
}

// argWriter turns partialArgs, which arrive in the order of the JSON document, into its text.
type argWriter struct {
	started bool
	broken  string
	done    map[string]bool
	key     string
	open    bool
	text    bool
	value   any
}

func (w *argWriter) add(pieces []map[string]json.RawMessage) string {
	var out strings.Builder
	if !w.started {
		w.started, w.done = true, map[string]bool{}
		out.WriteByte('{')
	}
	for _, p := range pieces {
		if w.broken == "" {
			w.piece(p, &out)
		}
	}
	return out.String()
}

func (w *argWriter) end() string {
	out := w.add(nil)
	var b strings.Builder
	w.endMember(&b)
	return out + b.String() + "}"
}

func (w *argWriter) piece(p map[string]json.RawMessage, out *strings.Builder) {
	var path string
	_ = json.Unmarshal(p["jsonPath"], &path)
	steps, ok := argPath(path)
	if !ok {
		w.broken = "it has the path " + strconv.Quote(path)
		return
	}
	value, has := pieceValue(p)
	if len(steps) == 0 || !has {
		return
	}
	key, ok := steps[0].(string)
	if !ok || w.done[key] {
		w.broken = "it returns to " + strconv.Quote(path)
		return
	}
	if !w.open || key != w.key {
		w.endMember(out)
		if len(w.done) > 0 {
			out.WriteByte(',')
		}
		name, _ := marshalPlain(key)
		out.Write(name)
		out.WriteByte(':')
		w.key, w.open = key, true
	}
	if s, isText := value.(string); isText && len(steps) == 1 {
		quoted, _ := marshalPlain(s)
		if !w.text {
			out.WriteByte('"')
			w.text = true
		}
		out.Write(quoted[1 : len(quoted)-1])
		return
	}
	if w.text {
		w.broken = "it changes the type of " + strconv.Quote(path)
		return
	}
	next, ok := putAt(w.value, steps[1:], value)
	if !ok {
		w.broken = "it skips to " + strconv.Quote(path)
		return
	}
	w.value = next
}

func (w *argWriter) endMember(out *strings.Builder) {
	if !w.open {
		return
	}
	if w.text {
		out.WriteByte('"')
	} else {
		raw, _ := marshalPlain(plainValue(w.value))
		out.Write(raw)
	}
	w.done[w.key] = true
	w.open, w.text, w.value = false, false, nil
}

func pieceValue(p map[string]json.RawMessage) (any, bool) {
	if raw, ok := p["stringValue"]; ok {
		var s string
		err := json.Unmarshal(raw, &s)
		return s, err == nil
	}
	for _, k := range []string{"numberValue", "boolValue"} {
		if raw, ok := p[k]; ok {
			return raw, true
		}
	}
	if _, ok := p["nullValue"]; ok {
		return json.RawMessage("null"), true
	}
	return nil, false
}

type (
	argObject struct {
		keys   []string
		values map[string]any
	}
	argList struct{ values []any }
	argText struct{ strings.Builder }
)

func putAt(at any, steps []any, v any) (any, bool) {
	if len(steps) == 0 {
		s, ok := v.(string)
		if !ok {
			return v, at == nil
		}
		if at == nil {
			at = &argText{}
		}
		t, ok := at.(*argText)
		if ok {
			t.WriteString(s)
		}
		return t, ok
	}
	switch step := steps[0].(type) {
	case string:
		if at == nil {
			at = &argObject{values: map[string]any{}}
		}
		o, ok := at.(*argObject)
		if !ok {
			return nil, false
		}
		old, has := o.values[step]
		child, ok := putAt(old, steps[1:], v)
		if !has {
			o.keys = append(o.keys, step)
		}
		o.values[step] = child
		return o, ok
	case int:
		if at == nil {
			at = &argList{}
		}
		l, ok := at.(*argList)
		if !ok || step > len(l.values) {
			return nil, false
		}
		if step == len(l.values) {
			l.values = append(l.values, nil)
		}
		child, ok := putAt(l.values[step], steps[1:], v)
		l.values[step] = child
		return l, ok
	}
	return nil, false
}

func plainValue(v any) any {
	switch x := v.(type) {
	case *argText:
		return x.String()
	case *argList:
		out := make([]any, len(x.values))
		for i, one := range x.values {
			out[i] = plainValue(one)
		}
		return out
	case *argObject:
		var b bytes.Buffer
		b.WriteByte('{')
		for i, k := range x.keys {
			if i > 0 {
				b.WriteByte(',')
			}
			name, _ := marshalPlain(k)
			val, _ := marshalPlain(plainValue(x.values[k]))
			fmt.Fprintf(&b, "%s:%s", name, val)
		}
		b.WriteByte('}')
		return json.RawMessage(b.Bytes())
	}
	return v
}

const maxArgDepth = 100

// argPath reads the part of RFC 9535 that names one place: $.a.b[0]['c d'].
func argPath(path string) ([]any, bool) {
	rest, ok := strings.CutPrefix(path, "$")
	if !ok {
		return nil, path == ""
	}
	var steps []any
	for rest != "" {
		if len(steps) == maxArgDepth {
			return nil, false
		}
		switch {
		case rest[0] == '.':
			name := rest[1:]
			if i := strings.IndexAny(name, ".["); i >= 0 {
				name = name[:i]
			}
			if name == "" {
				return nil, false
			}
			steps, rest = append(steps, name), rest[1+len(name):]
		case len(rest) > 2 && rest[0] == '[' && (rest[1] == '\'' || rest[1] == '"'):
			name, after, ok := quotedStep(rest[1:])
			if !ok {
				return nil, false
			}
			steps, rest = append(steps, name), after
		case rest[0] == '[':
			num, after, ok := strings.Cut(rest[1:], "]")
			i, err := strconv.Atoi(num)
			if !ok || err != nil || i < 0 {
				return nil, false
			}
			steps, rest = append(steps, i), after
		default:
			return nil, false
		}
	}
	return steps, true
}

func quotedStep(s string) (name, after string, ok bool) {
	quote := s[0]
	var b strings.Builder
	b.WriteByte('"')
	for i := 1; i < len(s); i++ {
		switch c := s[i]; {
		case c == '\\' && i+1 < len(s):
			i++
			if s[i] != '\'' {
				b.WriteByte('\\')
			}
			b.WriteByte(s[i])
		case c == quote:
			b.WriteByte('"')
			if i+1 >= len(s) || s[i+1] != ']' || json.Unmarshal([]byte(b.String()), &name) != nil {
				return "", "", false
			}
			return name, s[i+2:], true
		case c == '"':
			b.WriteString(`\"`)
		default:
			b.WriteByte(c)
		}
	}
	return "", "", false
}
