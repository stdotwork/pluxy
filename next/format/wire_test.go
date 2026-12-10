package format_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/format/anthropicmessages"
	"github.com/stdotwork/pluxy/next/format/formattest"
	"github.com/stdotwork/pluxy/next/format/geminigenerate"
	"github.com/stdotwork/pluxy/next/format/openaichat"
	"github.com/stdotwork/pluxy/next/format/openairesponses"
	"github.com/stdotwork/pluxy/next/llm"
)

type eventSink interface {
	Write(llm.Event) error
	Losses() []llm.Loss
}

type aggregator interface {
	Add(llm.Event)
	Response() ([]byte, error)
	Losses() []llm.Loss
}

type wireFormat struct {
	name       string
	parse      func(model string, stream bool, body []byte) (llm.Request, error)
	encode     func(llm.Request) ([]byte, []llm.Loss, error)
	toolNames  func(llm.Request) map[string]string
	decodeBody func([]byte) ([]llm.Event, []llm.Loss, error)
	newWriter  func(io.Writer) eventSink
	newAgg     func() aggregator
}

var wireFormats = []wireFormat{
	{
		name:       llm.FormatOpenAIChat,
		parse:      func(_ string, _ bool, b []byte) (llm.Request, error) { return openaichat.ParseRequest(b) },
		encode:     openaichat.EncodeRequest,
		toolNames:  openaichat.ToolNames,
		decodeBody: openaichat.DecodeResponseLosses,
		newWriter:  func(w io.Writer) eventSink { return openaichat.NewStreamWriter(w, true) },
		newAgg:     func() aggregator { return openaichat.NewAggregator() },
	},
	{
		name:       llm.FormatOpenAIResponses,
		parse:      func(_ string, _ bool, b []byte) (llm.Request, error) { return openairesponses.ParseRequest(b) },
		encode:     openairesponses.EncodeRequest,
		decodeBody: openairesponses.DecodeResponseLosses,
		newWriter:  func(w io.Writer) eventSink { return openairesponses.NewStreamWriter(w, llm.Request{Model: "m"}) },
		newAgg:     func() aggregator { return openairesponses.NewAggregator(llm.Request{Model: "m"}) },
	},
	{
		name:      llm.FormatAnthropicMessages,
		parse:     func(_ string, _ bool, b []byte) (llm.Request, error) { return anthropicmessages.ParseRequest(b) },
		encode:    anthropicmessages.EncodeRequest,
		toolNames: anthropicmessages.ToolNames,
		decodeBody: func(b []byte) ([]llm.Event, []llm.Loss, error) {
			return anthropicmessages.DecodeResponseLosses(b, true)
		},
		newWriter: func(w io.Writer) eventSink { return anthropicmessages.NewStreamWriter(w) },
		newAgg:    func() aggregator { return anthropicmessages.NewAggregator() },
	},
	{
		name:  llm.FormatGeminiGenerate,
		parse: geminigenerate.ParseRequest,
		encode: func(in llm.Request) ([]byte, []llm.Loss, error) {
			return geminigenerate.EncodeRequestWith(in, geminigenerate.EncodeOptions{})
		},
		toolNames:  geminigenerate.ToolNames,
		decodeBody: geminigenerate.DecodeResponseLosses,
		newWriter:  func(w io.Writer) eventSink { return geminigenerate.NewStreamWriter(w) },
		newAgg:     func() aggregator { return geminigenerate.NewAggregator() },
	},
}

func wireFormatNamed(name string) (wireFormat, bool) {
	for _, f := range wireFormats {
		if f.name == name {
			return f, true
		}
	}
	return wireFormat{}, false
}

type clientRequest struct {
	formattest.ClientRequest
	format wireFormat
}

func clientRequests(t *testing.T, literals bool) []clientRequest {
	t.Helper()
	all, err := formattest.ClientRequests("..", literals)
	if err != nil {
		t.Fatal(err)
	}
	var out []clientRequest
	for _, r := range all {
		if f, ok := wireFormatNamed(r.Format); ok {
			out = append(out, clientRequest{ClientRequest: r, format: f})
		}
	}
	return out
}

type upstreamReply struct {
	formattest.Reply
	aliases []string
	format  wireFormat
}

func corpusReplies(t *testing.T) []upstreamReply {
	t.Helper()
	all, err := formattest.Replies("..")
	if err != nil {
		t.Fatal(err)
	}
	var out []upstreamReply
	seen := map[string]int{}
	for _, r := range all {
		f, ok := wireFormatNamed(r.Format)
		if !ok || !r.Clean {
			continue
		}
		key := r.Format + "\n" + string(r.Body) + "\n" + string(bytes.Join(r.Frames, []byte("\n")))
		if i, ok := seen[key]; ok {
			out[i].aliases = append(out[i].aliases, r.Name)
			continue
		}
		seen[key] = len(out)
		out = append(out, upstreamReply{Reply: r, aliases: []string{r.Name}, format: f})
	}
	return out
}

func decodeReply(f wireFormat, r upstreamReply) ([]llm.Event, []llm.Loss, error) {
	if r.Frames == nil {
		evs, losses, err := f.decodeBody(r.Body)
		return wireEvents(evs), losses, err
	}
	return decodeFrames(f, r.Frames)
}

func decodeFrames(f wireFormat, frames [][]byte) ([]llm.Event, []llm.Loss, error) {
	d := formattest.NewDecoder(f.name)
	var evs []llm.Event
	for _, fr := range frames {
		e, err := d.Decode(fr)
		if err != nil {
			return nil, nil, err
		}
		evs = append(evs, e...)
	}
	end, err := d.Close()
	if err != nil {
		return nil, nil, err
	}
	return wireEvents(append(evs, end...)), d.Losses(), nil
}

func wireEvents(evs []llm.Event) []llm.Event {
	b, err := json.Marshal(evs)
	if err != nil {
		panic(err)
	}
	var out []llm.Event
	if err := json.Unmarshal(b, &out); err != nil {
		panic(err)
	}
	return out
}

func renderBody(f wireFormat, evs []llm.Event) ([]byte, []llm.Loss, error) {
	a := f.newAgg()
	for _, ev := range evs {
		a.Add(ev)
	}
	b, err := a.Response()
	return b, a.Losses(), err
}

func renderStream(f wireFormat, evs []llm.Event) ([][]byte, []llm.Loss, error) {
	var buf bytes.Buffer
	w := f.newWriter(&buf)
	for _, ev := range evs {
		if err := w.Write(ev); err != nil {
			return nil, nil, err
		}
	}
	var frames [][]byte
	for _, line := range strings.Split(buf.String(), "\n") {
		if d, ok := strings.CutPrefix(line, "data: "); ok {
			frames = append(frames, []byte(d))
		}
	}
	return frames, w.Losses(), nil
}

func decodeJSON(b []byte) (any, error) {
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	var v any
	if err := d.Decode(&v); err != nil {
		return nil, err
	}
	if d.More() {
		return nil, fmt.Errorf("more than one JSON value")
	}
	return v, nil
}

func jsonDiff(path string, a, b any, out *[]string) {
	switch av := a.(type) {
	case map[string]any:
		bv, ok := b.(map[string]any)
		if !ok {
			*out = append(*out, path)
			return
		}
		keys := map[string]bool{}
		for k := range av {
			keys[k] = true
		}
		for k := range bv {
			keys[k] = true
		}
		for _, k := range slices.Sorted(func(yield func(string) bool) {
			for k := range keys {
				if !yield(k) {
					return
				}
			}
		}) {
			x, okx := av[k]
			y, oky := bv[k]
			if okx && oky {
				jsonDiff(joinPath(path, k), x, y, out)
			} else {
				*out = append(*out, joinPath(path, k))
			}
		}
	case []any:
		bv, ok := b.([]any)
		if !ok {
			*out = append(*out, path)
			return
		}
		for i := 0; i < max(len(av), len(bv)); i++ {
			p := fmt.Sprintf("%s[%d]", path, i)
			if i < len(av) && i < len(bv) {
				jsonDiff(p, av[i], bv[i], out)
			} else {
				*out = append(*out, p)
			}
		}
	default:
		if !jsonScalarEqual(a, b) {
			*out = append(*out, path)
		}
	}
}

func jsonScalarEqual(a, b any) bool {
	an, aok := a.(json.Number)
	bn, bok := b.(json.Number)
	if aok && bok {
		af, aerr := an.Float64()
		bf, berr := bn.Float64()
		return aerr == nil && berr == nil && af == bf
	}
	return a == b
}

func joinPath(path, key string) string {
	if path == "" {
		return key
	}
	return path + "." + key
}

func pathsMeet(a, b string) bool {
	return a == b || under(a, b) || under(b, a)
}

func under(p, parent string) bool {
	return strings.HasPrefix(p, parent+".") || strings.HasPrefix(p, parent+"[")
}

func lossCovers(losses []llm.Loss, path string) bool {
	for _, l := range losses {
		if pathsMeet(l.Path, path) {
			return true
		}
	}
	return false
}
