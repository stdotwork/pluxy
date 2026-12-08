package route

import (
	"bytes"
	"encoding/json"
	"slices"

	"github.com/stdotwork/pluxy/next/llm"
)

func Renamed(req llm.Request, upstream string) llm.Request {
	if upstream == "" || upstream == req.Model {
		return req
	}
	req.Model = upstream
	if req.Native != nil {
		if body, ok := setModel(req.Native.Body, requestModelPaths, upstream); ok {
			n := *req.Native
			// Gemini's model is in the request path.
			if n.IsParsed() && n.Format != llm.FormatGeminiGenerate {
				n.Parsed = body
			}
			n.Body = body
			req.Native = &n
		}
	}
	return req
}

func SentAs(req llm.Request, upstream string) llm.Request {
	model, thinking := llm.SplitThinkingSuffix(upstream)
	req = Renamed(req, model)
	if thinking != "" {
		req.Options.ThinkingSuffix = thinking
		req.Options.ReasoningEffort = llm.ThinkingEffort(thinking)
	}
	return req
}

func ReplyRenamed(raw json.RawMessage, model string) json.RawMessage {
	if !json.Valid(raw) {
		return raw
	}
	if out, ok := setModel(raw, replyModelPaths, model); ok {
		return out
	}
	return raw
}

type modelPaths struct {
	keys  []string
	under map[string]*modelPaths
}

var (
	requestModelPaths = &modelPaths{keys: []string{"model"}}
	replyModelPaths   = &modelPaths{keys: []string{"model", "modelVersion"}, under: map[string]*modelPaths{
		"response": {keys: []string{"model", "modelVersion"}},
		"message":  {keys: []string{"model"}},
	}}
)

type byteRange struct{ start, end int }

func setModel(body json.RawMessage, paths *modelPaths, model string) (json.RawMessage, bool) {
	spans, ok := modelSpans(nil, body, 0, paths)
	if !ok || len(spans) == 0 {
		return nil, false
	}
	name, err := json.Marshal(model)
	if err != nil {
		return nil, false
	}
	out := make([]byte, 0, len(body)+len(spans)*len(name))
	at := 0
	for _, sp := range spans {
		out = append(append(out, body[at:sp.start]...), name...)
		at = sp.end
	}
	return append(out, body[at:]...), true
}

func modelSpans(spans []byteRange, object []byte, offset int, paths *modelPaths) ([]byteRange, bool) {
	dec := json.NewDecoder(bytes.NewReader(object))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return spans, false
	}
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			return spans, false
		}
		key, _ := t.(string)
		var v json.RawMessage
		if err := dec.Decode(&v); err != nil {
			return spans, false
		}
		nested := paths.under[key]
		if !slices.Contains(paths.keys, key) && (nested == nil || v[0] != '{') {
			continue
		}
		end := int(dec.InputOffset())
		start := end - len(v)
		if start < 0 || !bytes.Equal(object[start:end], v) {
			return spans, false
		}
		if nested == nil {
			spans = append(spans, byteRange{offset + start, offset + end})
			continue
		}
		var ok bool
		if spans, ok = modelSpans(spans, v, offset+start, nested); !ok {
			return spans, false
		}
	}
	return spans, true
}
