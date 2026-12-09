package format_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/corpus"
	"github.com/stdotwork/pluxy/next/format/anthropicmessages"
	"github.com/stdotwork/pluxy/next/format/formattest"
	"github.com/stdotwork/pluxy/next/format/geminigenerate"
	"github.com/stdotwork/pluxy/next/format/openaichat"
	"github.com/stdotwork/pluxy/next/format/openairesponses"
	"github.com/stdotwork/pluxy/next/llm"
)

type streamDecoder interface {
	Decode([]byte) ([]llm.Event, error)
	Close() ([]llm.Event, error)
	Losses() []llm.Loss
}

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
	newDecoder func() streamDecoder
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
		newDecoder: func() streamDecoder { return openaichat.NewStreamDecoder() },
		newWriter:  func(w io.Writer) eventSink { return openaichat.NewStreamWriter(w, true) },
		newAgg:     func() aggregator { return openaichat.NewAggregator() },
	},
	{
		name:       llm.FormatOpenAIResponses,
		parse:      func(_ string, _ bool, b []byte) (llm.Request, error) { return openairesponses.ParseRequest(b) },
		encode:     openairesponses.EncodeRequest,
		decodeBody: openairesponses.DecodeResponseLosses,
		newDecoder: func() streamDecoder { return openairesponses.NewStreamDecoder() },
		newWriter:  func(w io.Writer) eventSink { return openairesponses.NewStreamWriter(w, llm.Request{Model: "m"}) },
		newAgg:     func() aggregator { return openairesponses.NewAggregator(llm.Request{Model: "m"}) },
	},
	{
		name:       llm.FormatAnthropicMessages,
		parse:      func(_ string, _ bool, b []byte) (llm.Request, error) { return anthropicmessages.ParseRequest(b) },
		encode:     anthropicmessages.EncodeRequest,
		toolNames:  anthropicmessages.ToolNames,
		decodeBody: anthropicmessages.DecodeResponseLosses,
		newDecoder: func() streamDecoder { return anthropicmessages.NewStreamDecoder() },
		newWriter:  func(w io.Writer) eventSink { return anthropicmessages.NewStreamWriter(w) },
		newAgg:     func() aggregator { return anthropicmessages.NewAggregator() },
	},
	{
		name:       llm.FormatGeminiGenerate,
		parse:      geminigenerate.ParseRequest,
		encode:     geminigenerate.EncodeRequest,
		toolNames:  geminigenerate.ToolNames,
		decodeBody: geminigenerate.DecodeResponseLosses,
		newDecoder: func() streamDecoder { return geminigenerate.NewStreamDecoder() },
		newWriter:  func(w io.Writer) eventSink { return geminigenerate.NewStreamWriter(w) },
		newAgg:     func() aggregator { return geminigenerate.NewAggregator() },
	},
}

func wireFormatNamed(name string) wireFormat {
	for _, f := range wireFormats {
		if f.name == name {
			return f
		}
	}
	panic("no wire format " + name)
}

type clientRequest struct {
	name    string
	aliases []string
	format  wireFormat
	model   string
	stream  bool
	body    []byte
}

func clientRequests(t *testing.T, literals bool) []clientRequest {
	t.Helper()
	all, err := formattest.CorpusRequests("..")
	if err != nil {
		t.Fatal(err)
	}
	if literals {
		lits, err := formattest.LiteralRequests("..")
		if err != nil {
			t.Fatal(err)
		}
		all = append(all, lits...)
	}
	var out []clientRequest
	seen := map[string]int{}
	for _, r := range all {
		path, _, _ := strings.Cut(r.Path, "?")
		var c clientRequest
		switch {
		case path == "/v1/chat/completions":
			c.format = wireFormatNamed(llm.FormatOpenAIChat)
		case path == "/v1/responses" || path == "/backend-api/codex/responses":
			c.format = wireFormatNamed(llm.FormatOpenAIResponses)
		case path == "/v1/messages":
			c.format = wireFormatNamed(llm.FormatAnthropicMessages)
		case strings.HasPrefix(path, "/v1beta/models/"):
			model, method, _ := strings.Cut(strings.TrimPrefix(path, "/v1beta/models/"), ":")
			if method != "generateContent" && method != "streamGenerateContent" {
				continue
			}
			c.format, c.model, c.stream = wireFormatNamed(llm.FormatGeminiGenerate), model, method == "streamGenerateContent"
		default:
			continue
		}
		key := c.format.name + "\n" + c.model + "\n" + strconv.FormatBool(c.stream) + "\n" + string(r.Body)
		name := r.Source + ": " + r.Name
		if i, ok := seen[key]; ok {
			out[i].aliases = append(out[i].aliases, name)
			continue
		}
		seen[key] = len(out)
		c.name, c.aliases, c.body = name, []string{name}, r.Body
		out = append(out, c)
	}
	return out
}

type upstreamReply struct {
	name    string
	aliases []string
	format  wireFormat
	body    []byte
	sse     [][]byte
}

func corpusReplies(t *testing.T) []upstreamReply {
	t.Helper()
	cases, err := corpus.LoadCases(filepath.Join("..", "corpus", "cases"))
	if err != nil {
		t.Fatal(err)
	}
	var out []upstreamReply
	seen := map[string]int{}
	for _, c := range cases {
		for i, rep := range c.Upstream {
			if rep.Abort || rep.Hold || (rep.Status != 0 && rep.Status != 200) || rep.BodyText != nil {
				continue
			}
			r := upstreamReply{name: c.Format + "/" + c.Provider + "/" + c.Name + "#" + strconv.Itoa(i)}
			var first []byte
			switch {
			case len(rep.SSE) > 0:
				for _, ev := range rep.SSE {
					if ev.Raw != nil || ev.Comment != nil {
						continue
					}
					var s string
					if json.Unmarshal(ev.Data, &s) == nil {
						r.sse = append(r.sse, []byte(s))
						continue
					}
					r.sse = append(r.sse, ev.Data)
					if first == nil {
						first = ev.Data
					}
				}
			case len(rep.Body) > 0:
				r.body, first = rep.Body, rep.Body
			}
			name, ok := replyFormat(first)
			if !ok {
				continue
			}
			r.format = wireFormatNamed(name)
			key := name + "\n" + string(r.body) + "\n" + string(bytes.Join(r.sse, []byte("\n")))
			if i, ok := seen[key]; ok {
				out[i].aliases = append(out[i].aliases, r.name)
				continue
			}
			seen[key] = len(out)
			r.aliases = []string{r.name}
			out = append(out, r)
		}
	}
	return out
}

func replyFormat(first []byte) (string, bool) {
	var m map[string]json.RawMessage
	if json.Unmarshal(first, &m) != nil || m == nil || m["error"] != nil {
		return "", false
	}
	var object, typ string
	_ = json.Unmarshal(m["object"], &object)
	_ = json.Unmarshal(m["type"], &typ)
	switch {
	case object == "chat.completion" || object == "chat.completion.chunk":
		return llm.FormatOpenAIChat, true
	case object == "response" || strings.HasPrefix(typ, "response."):
		return llm.FormatOpenAIResponses, true
	case typ == "message" || typ == "message_start":
		return llm.FormatAnthropicMessages, true
	case m["candidates"] != nil:
		return llm.FormatGeminiGenerate, true
	}
	return "", false
}

func decodeReply(f wireFormat, r upstreamReply) ([]llm.Event, []llm.Loss, error) {
	if r.sse == nil {
		evs, losses, err := f.decodeBody(r.body)
		return wireEvents(evs), losses, err
	}
	return decodeFrames(f, r.sse)
}

func decodeFrames(f wireFormat, frames [][]byte) ([]llm.Event, []llm.Loss, error) {
	d := f.newDecoder()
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
