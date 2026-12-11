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
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/sdk"
)

const (
	DecoderCuts = 2048
	writerCuts  = 24
	MaxFuzzBody = 64 << 10
)

func CorpusStreams(next string) ([]Reply, error) {
	replies, err := Replies(next)
	if err != nil {
		return nil, err
	}
	var out []Reply
	seen := map[string]bool{}
	perFormat := map[string]int{}
	for _, r := range replies {
		if r.Stream == nil || seen[string(r.Stream)] {
			continue
		}
		seen[string(r.Stream)] = true
		perFormat[r.Format]++
		out = append(out, r)
	}
	for _, f := range []string{llm.FormatOpenAIChat, llm.FormatOpenAIResponses, llm.FormatAnthropicMessages, llm.FormatGeminiGenerate} {
		if perFormat[f] < 10 {
			return nil, fmt.Errorf("only %d corpus streams in %s", perFormat[f], f)
		}
	}
	return out, nil
}

func StreamsOf(streams []Reply, format string) []Reply {
	return slices.DeleteFunc(slices.Clone(streams), func(s Reply) bool { return s.Format != format })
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

func CheckSplits[T any](t *testing.T, streams []Reply, most int, run func(Reply, io.Reader) T) {
	t.Helper()
	var failed []string
	for _, s := range streams {
		want := run(s, bytes.NewReader(s.Stream))
		for label, r := range splitReaders(s.Name, s.Stream, most) {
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

func relay(body io.Reader, dec Decoder) relayed {
	var c collector
	err := sdk.RelayStream(context.Background(), body, &c, dec)
	r := relayed{Events: c.events, Err: err, Losses: dec.Losses(), Usage: dec.Usage()}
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
		CheckSplits(t, StreamsOf(streams, format), DecoderCuts, func(_ Reply, r io.Reader) relayed {
			return relay(r, NewDecoder(format))
		})
	})
	t.Run("writer", func(t *testing.T) {
		CheckSplits(t, slices.DeleteFunc(slices.Clone(streams), func(s Reply) bool { return s.Format == "" }), writerCuts, func(s Reply, r io.Reader) written {
			var out bytes.Buffer
			return writeAll(newWriter(&out), &out, relay(r, NewDecoder(s.Format)).Events)
		})
	})
}

type written struct {
	Client []byte
	Err    error
}

func writeAll(w EventWriter, out *bytes.Buffer, events []llm.Event) written {
	for _, ev := range events {
		if err := w.Write(ev); err != nil {
			return written{Client: MaskIDs(MaskClock(out.Bytes())), Err: err}
		}
	}
	return written{Client: MaskIDs(MaskClock(out.Bytes()))}
}

func requestBodies(next, format string) ([][]byte, error) {
	reqs, err := ClientRequests(next, true)
	if err != nil {
		return nil, err
	}
	var out [][]byte
	seen := map[string]bool{}
	for _, r := range reqs {
		if r.Format == format && !seen[string(r.Body)] {
			seen[string(r.Body)] = true
			out = append(out, r.Body)
		}
	}
	if len(out) < 20 {
		return nil, fmt.Errorf("only %d request bodies", len(out))
	}
	return out, nil
}

func FuzzParse(f *testing.F, next, format string, parse func([]byte) (llm.Request, error), encode func(llm.Request) ([]byte, []llm.Loss, error)) {
	bodies, err := requestBodies(next, format)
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
		f.Add(s.Stream)
	}
	f.Fuzz(func(t *testing.T, body []byte) {
		if len(body) > MaxFuzzBody {
			return
		}
		whole := relay(bytes.NewReader(body), NewDecoder(format))
		if again := relay(bytes.NewReader(body), NewDecoder(format)); !reflect.DeepEqual(again, whole) {
			t.Skip("decoding this input twice gives different results, so splitting it cannot be compared")
		}
		if split := relay(iotest.OneByteReader(bytes.NewReader(body)), NewDecoder(format)); !reflect.DeepEqual(split, whole) {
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
