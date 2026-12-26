package rawjson

import (
	"bytes"
	"encoding/json"
	"slices"

	"github.com/stdotwork/pluxy/internal/jsonscan"
	"github.com/stdotwork/pluxy/sdk/llm"
)

func Object(raw []byte) map[string]json.RawMessage {
	var space [16]jsonscan.Member
	members, ok := jsonscan.AppendObject(space[:0], raw)
	if !ok {
		return nil
	}
	return objectOf(raw, members, nil)
}

func DecodeObject(raw []byte, v any) (map[string]json.RawMessage, error) {
	var space [16]jsonscan.Member
	members, ok, err := jsonscan.UnmarshalObject(space[:0], raw, v)
	if !ok {
		return nil, err
	}
	return objectOf(raw, members, nil), err
}

func DecodeValidObject(raw []byte, v any) (map[string]json.RawMessage, error) {
	return DecodeValidObjectInto(raw, v, nil)
}

func DecodeValidObjectInto(raw []byte, v any, dst map[string]json.RawMessage) (map[string]json.RawMessage, error) {
	var space [16]jsonscan.Member
	members, ok, err := jsonscan.UnmarshalValidObject(space[:0], raw, v)
	if !ok {
		return nil, err
	}
	return objectOf(raw, members, dst), err
}

func objectOf(raw []byte, members []jsonscan.Member, m map[string]json.RawMessage) map[string]json.RawMessage {
	if m == nil {
		m = make(map[string]json.RawMessage, len(members))
	}
	for _, mem := range members {
		k, ok := jsonscan.Unquote(mem.Key)
		if !ok {
			var m map[string]json.RawMessage
			_ = json.Unmarshal(raw, &m)
			return m
		}
		m[k] = mem.Value
	}
	return m
}

func Rest(m map[string]json.RawMessage, modelled ...string) json.RawMessage {
	rest := map[string]json.RawMessage{}
	for k, v := range m {
		if !slices.Contains(modelled, k) {
			rest[k] = v
		}
	}
	return Encode(rest)
}

func Encode(m map[string]json.RawMessage) json.RawMessage {
	if len(m) == 0 {
		return nil
	}
	b, err := jsonscan.Marshal(m)
	if err != nil {
		return nil
	}
	return b
}

func Origin(format, path string, m map[string]json.RawMessage, modelled []string, nested map[string]json.RawMessage) *llm.Origin {
	var rest map[string]json.RawMessage
	keep := func(k string, v json.RawMessage) {
		if rest == nil {
			rest = map[string]json.RawMessage{}
		}
		rest[k] = v
	}
	for k, v := range m {
		if !slices.Contains(modelled, k) {
			keep(k, v)
		}
	}
	for k, v := range nested {
		if len(v) > 0 {
			keep(k, v)
		}
	}
	return &llm.Origin{Format: format, Path: path, Raw: Encode(rest)}
}

func Merge(obj []byte, raw json.RawMessage) []byte {
	extra := Object(raw)
	if len(extra) == 0 {
		return obj
	}
	m := Object(obj)
	if m == nil {
		return obj
	}
	for k, v := range extra {
		cur, ok := m[k]
		switch {
		case !ok:
			m[k] = v
		case Object(cur) != nil && Object(v) != nil:
			m[k] = Merge(cur, v)
		}
	}
	b, err := jsonscan.Marshal(m)
	if err != nil {
		return obj
	}
	return b
}

func Losses(o *llm.Origin, to string) []llm.Loss {
	if o == nil || o.Format == to || len(o.Raw) == 0 {
		return nil
	}
	m := Object(o.Raw)
	if o.Format == llm.FormatOpenAIResponses && isAgentMessage(m) {
		for _, k := range []string{"type", "id", "status", "content"} {
			delete(m, k)
		}
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	out := make([]llm.Loss, 0, len(keys))
	for _, k := range keys {
		if replyMetadata(o.Format, k, m[k]) {
			out = append(out, llm.Loss{Kind: llm.LossApproximated, Path: Join(o.Path, k), Detail: "a past reply's " + k + " have no place in " + to + "; its text is sent without them"})
			continue
		}
		out = append(out, llm.Loss{Kind: llm.LossDropped, Path: Join(o.Path, k), Detail: "no place for it in " + to})
	}
	return out
}

var replyMetadataKeys = map[string][]string{
	llm.FormatOpenAIResponses:   {"annotations", "logprobs"},
	llm.FormatOpenAIChat:        {"annotations"},
	llm.FormatAnthropicMessages: {"citations"},
}

func replyMetadata(format, key string, v json.RawMessage) bool {
	trimmed := bytes.TrimSpace(v)
	return slices.Contains(replyMetadataKeys[format], key) && len(trimmed) > 0 && trimmed[0] == '['
}

func isAgentMessage(m map[string]json.RawMessage) bool {
	t, ok := Text(m["type"])
	return ok && t == "agent_message"
}

func Text(raw json.RawMessage) (string, bool) {
	var s string
	if len(raw) == 0 || raw[0] != '"' || json.Unmarshal(raw, &s) != nil || s == "" {
		return "", false
	}
	return s, true
}

func With(modelled []string, extra ...string) []string {
	return slices.Concat(modelled, extra)
}

func Join(path, key string) string {
	if path == "" {
		return key
	}
	return path + "." + key
}
