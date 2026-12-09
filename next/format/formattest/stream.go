package formattest

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"io"
	"iter"
	"math/rand/v2"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/stdotwork/pluxy/next/corpus"
	"github.com/stdotwork/pluxy/next/format/anthropicmessages"
	"github.com/stdotwork/pluxy/next/format/geminigenerate"
	"github.com/stdotwork/pluxy/next/format/openaichat"
	"github.com/stdotwork/pluxy/next/format/openairesponses"
	"github.com/stdotwork/pluxy/next/format/sse"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/sdk"
)

const (
	DecoderCuts = 2048
	writerCuts  = 24
	MaxFuzzBody = 64 << 10
)

type Stream struct {
	Name   string
	Format string
	Body   []byte
}

var decoders = map[string]func() sdk.StreamDecoder{
	llm.FormatOpenAIChat:        func() sdk.StreamDecoder { return openaichat.NewStreamDecoder() },
	llm.FormatOpenAIResponses:   func() sdk.StreamDecoder { return openairesponses.NewStreamDecoder() },
	llm.FormatAnthropicMessages: func() sdk.StreamDecoder { return anthropicmessages.NewStreamDecoder() },
	llm.FormatGeminiGenerate:    func() sdk.StreamDecoder { return geminigenerate.NewStreamDecoder() },
}

func CorpusStreams(next string) ([]Stream, error) {
	cases, err := corpus.LoadCases(filepath.Join(next, "corpus", "cases"))
	if err != nil {
		return nil, err
	}
	var out []Stream
	seen := map[string]bool{}
	perFormat := map[string]int{}
	for _, c := range cases {
		for i, rep := range c.Upstream {
			if len(rep.SSE) == 0 {
				continue
			}
			var body bytes.Buffer
			for _, ev := range rep.SSE {
				body.Write(corpus.EncodeSSE(ev))
			}
			if seen[body.String()] {
				continue
			}
			seen[body.String()] = true
			f := upstreamFormat(body.Bytes())
			perFormat[f]++
			out = append(out, Stream{Name: c.Format + "/" + c.Provider + "/" + c.Name + "#" + strconv.Itoa(i), Format: f, Body: body.Bytes()})
		}
	}
	for f := range decoders {
		if perFormat[f] < 10 {
			return nil, fmt.Errorf("only %d corpus streams in %s", perFormat[f], f)
		}
	}
	return out, nil
}

func StreamsOf(streams []Stream, format string) []Stream {
	return slices.DeleteFunc(slices.Clone(streams), func(s Stream) bool { return s.Format != format })
}

func upstreamFormat(body []byte) string {
	r := sse.NewReader(bytes.NewReader(body))
	for {
		e, err := r.Next()
		if err != nil {
			return ""
		}
		var head struct {
			Type       string          `json:"type"`
			Choices    json.RawMessage `json:"choices"`
			Candidates json.RawMessage `json:"candidates"`
		}
		if json.Unmarshal([]byte(e.Data), &head) != nil {
			continue
		}
		switch {
		case strings.HasPrefix(head.Type, "response."):
			return llm.FormatOpenAIResponses
		case strings.HasPrefix(head.Type, "message_") || strings.HasPrefix(head.Type, "content_block_"):
			return llm.FormatAnthropicMessages
		case head.Candidates != nil:
			return llm.FormatGeminiGenerate
		case head.Choices != nil:
			return llm.FormatOpenAIChat
		}
	}
}

func cuts(name string, n, most int) []int {
	if n-1 <= most {
		cuts := make([]int, 0, n)
		for k := 1; k < n; k++ {
			cuts = append(cuts, k)
		}
		return cuts
	}
	h := fnv.New64a()
	_, _ = io.WriteString(h, name)
	rng := rand.New(rand.NewPCG(h.Sum64(), uint64(n)))
	cuts := make([]int, most)
	for i := range cuts {
		cuts[i] = 1 + rng.IntN(n-1)
	}
	slices.Sort(cuts)
	return slices.Compact(cuts)
}

func splitReaders(name string, body []byte, most int) iter.Seq2[string, io.Reader] {
	return func(yield func(string, io.Reader) bool) {
		if !yield("one byte per read", iotest.OneByteReader(bytes.NewReader(body))) {
			return
		}
		for _, k := range cuts(name, len(body), most) {
			if !yield("cut at byte "+strconv.Itoa(k), io.MultiReader(bytes.NewReader(body[:k]), bytes.NewReader(body[k:]))) {
				return
			}
		}
	}
}

func CheckSplits[T any](t *testing.T, streams []Stream, most int, run func(Stream, io.Reader) T) {
	t.Helper()
	var failed []string
	for _, s := range streams {
		want := run(s, bytes.NewReader(s.Body))
		for label, r := range splitReaders(s.Name, s.Body, most) {
			if got := run(s, r); !reflect.DeepEqual(got, want) {
				if len(failed) < 3 {
					t.Errorf("%s, %s: %s", s.Name, label, Mismatch(want, got))
				}
				failed = append(failed, s.Name)
				break
			}
		}
	}
	if len(failed) > 0 {
		t.Errorf("%d of %d streams give another result when split: %s", len(failed), len(streams), clip(strings.Join(failed, ", "), 600))
	}
}

func Mismatch(want, got any) string {
	w, g := describe(want), describe(got)
	i := 0
	for i < len(w) && i < len(g) && w[i] == g[i] {
		i++
	}
	from := max(0, i-120)
	return fmt.Sprintf("differs from whole input at byte %d of its description:\n  whole: …%s\n  split: …%s", i, clip(w[from:], 300), clip(g[from:], 300))
}

func describe(v any) string {
	b, err := json.Marshal(errorsAsText(reflect.ValueOf(v)).Interface())
	if err != nil {
		return fmt.Sprintf("%+v", v)
	}
	return string(b)
}

var errorType = reflect.TypeFor[error]()

func errorsAsText(v reflect.Value) reflect.Value {
	if v.Kind() != reflect.Struct {
		return v
	}
	fields := make([]reflect.StructField, v.NumField())
	values := make([]reflect.Value, v.NumField())
	for i := range fields {
		fields[i] = v.Type().Field(i)
		values[i] = v.Field(i)
		switch fields[i].Type {
		case reflect.TypeFor[[]byte]():
			fields[i].Type = reflect.TypeFor[string]()
			values[i] = reflect.ValueOf(string(values[i].Bytes()))
		case errorType:
			fields[i].Type = reflect.TypeFor[string]()
			text := ""
			if !values[i].IsNil() {
				text = fmt.Sprintf("%T: %v", values[i].Interface(), values[i].Interface())
			}
			values[i] = reflect.ValueOf(text)
		}
	}
	out := reflect.New(reflect.StructOf(fields)).Elem()
	for i, f := range values {
		out.Field(i).Set(f)
	}
	return out
}

func clip(s string, n int) string {
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}

type relayed struct {
	Events []llm.Event
	Err    error
	Losses []llm.Loss
	Usage  *llm.Usage
}

type collector struct{ events []llm.Event }

func (c *collector) Send(ev llm.Event) error {
	c.events = append(c.events, ev)
	return nil
}

func relay(body io.Reader, dec sdk.StreamDecoder) relayed {
	var c collector
	err := sdk.RelayStream(context.Background(), body, &c, dec)
	r := relayed{Events: c.events, Err: err, Usage: dec.Usage()}
	if l, ok := dec.(interface{ Losses() []llm.Loss }); ok {
		r.Losses = l.Losses()
	}
	return r
}

type EventWriter interface{ Write(llm.Event) error }

func CheckStreamSplits(t *testing.T, next, format string, newWriter func(io.Writer) EventWriter) {
	t.Helper()
	streams, err := CorpusStreams(next)
	if err != nil {
		t.Fatal(err)
	}
	t.Run("decoder", func(t *testing.T) {
		CheckSplits(t, StreamsOf(streams, format), DecoderCuts, func(_ Stream, r io.Reader) relayed {
			return relay(r, decoders[format]())
		})
	})
	t.Run("writer", func(t *testing.T) {
		CheckSplits(t, slices.DeleteFunc(slices.Clone(streams), func(s Stream) bool { return s.Format == "" }), writerCuts, func(s Stream, r io.Reader) written {
			var out bytes.Buffer
			return writeAll(newWriter(&out), &out, relay(r, decoders[s.Format]()).Events)
		})
	})
}

type written struct {
	Client []byte
	Err    error
}

var unstable = regexp.MustCompile(`[0-9a-f]{24}|"created(_at)?":[0-9]+`)

func writeAll(w EventWriter, out *bytes.Buffer, events []llm.Event) written {
	for _, ev := range events {
		if err := w.Write(ev); err != nil {
			return written{Client: unstable.ReplaceAll(out.Bytes(), []byte("~")), Err: err}
		}
	}
	return written{Client: unstable.ReplaceAll(out.Bytes(), []byte("~"))}
}

func requestBodies(next string, keep func(route string) bool) ([][]byte, error) {
	cs, err := CorpusRequests(next)
	if err != nil {
		return nil, err
	}
	ls, err := LiteralRequests(next)
	if err != nil {
		return nil, err
	}
	var out [][]byte
	seen := map[string]bool{}
	for _, r := range append(cs, ls...) {
		route, _, _ := strings.Cut(r.Path, "?")
		if keep(route) && !seen[string(r.Body)] {
			seen[string(r.Body)] = true
			out = append(out, r.Body)
		}
	}
	if len(out) < 20 {
		return nil, fmt.Errorf("only %d request bodies", len(out))
	}
	return out, nil
}

func FuzzParse(f *testing.F, next string, keep func(route string) bool, parse func([]byte) (llm.Request, error), encode func(llm.Request) ([]byte, []llm.Loss, error)) {
	bodies, err := requestBodies(next, keep)
	if err != nil {
		f.Fatal(err)
	}
	for _, b := range bodies {
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, body []byte) {
		if len(body) > MaxFuzzBody {
			return
		}
		req, err := parse(body)
		if err != nil {
			return
		}
		if _, _, err := encode(req); err != nil && !clientRefusal(err) {
			t.Fatalf("parsed %q, then encoding it failed with %T: %v", body, err, err)
		}
	})
}

func FuzzStreamDecoder(f *testing.F, next, format string, newWriter func(io.Writer) EventWriter) {
	streams, err := CorpusStreams(next)
	if err != nil {
		f.Fatal(err)
	}
	for _, s := range StreamsOf(streams, format) {
		f.Add(s.Body)
	}
	f.Fuzz(func(t *testing.T, body []byte) {
		if len(body) > MaxFuzzBody {
			return
		}
		whole := relay(bytes.NewReader(body), decoders[format]())
		if again := relay(bytes.NewReader(body), decoders[format]()); !reflect.DeepEqual(again, whole) {
			t.Skip("decoding this input twice gives different results, so splitting it cannot be compared")
		}
		if split := relay(iotest.OneByteReader(bytes.NewReader(body)), decoders[format]()); !reflect.DeepEqual(split, whole) {
			t.Fatalf("one byte per read: %s", Mismatch(whole, split))
		}
		var out bytes.Buffer
		writeAll(newWriter(&out), &out, whole.Events)
	})
}

func clientRefusal(err error) bool {
	e, ok := err.(*llm.Error)
	return ok && (e.Code == llm.CodeInvalidRequest || e.Code == llm.CodeUnsupported)
}
