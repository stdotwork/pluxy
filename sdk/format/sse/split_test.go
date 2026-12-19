package sse_test

import (
	"bytes"
	"io"
	"reflect"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/stdotwork/pluxy/sdk/format/formattest"
	"github.com/stdotwork/pluxy/sdk/format/sse"
)

type read struct {
	Events []sse.Event
	Err    error
}

func readAll(r io.Reader) read {
	sr := sse.NewReader(r)
	var out read
	for {
		e, err := sr.Next()
		if err == io.EOF {
			return out
		}
		if err != nil {
			out.Err = err
			return out
		}
		out.Events = append(out.Events, e)
	}
}

func withLineEnds(streams []formattest.Reply, end string) []formattest.Reply {
	out := make([]formattest.Reply, len(streams))
	for i, s := range streams {
		out[i] = formattest.Reply{Name: s.Name + " " + strings.NewReplacer("\r", `\r`, "\n", `\n`).Replace(end), Format: s.Format, Stream: bytes.ReplaceAll(s.Stream, []byte("\n"), []byte(end))}
	}
	return out
}

func TestReaderSplits(t *testing.T) {
	streams, err := formattest.CorpusStreams("../../..")
	if err != nil {
		t.Fatal(err)
	}
	for _, end := range []string{"\n", "\r\n", "\r"} {
		formattest.CheckSplits(t, withLineEnds(streams, end), formattest.DecoderCuts, func(_ formattest.Reply, r io.Reader) read { return readAll(r) })
	}
}

func FuzzReader(f *testing.F) {
	streams, err := formattest.CorpusStreams("../../..")
	if err != nil {
		f.Fatal(err)
	}
	for _, s := range streams {
		f.Add(s.Stream, uint16(len(s.Stream)/2))
	}
	f.Fuzz(func(t *testing.T, body []byte, cut uint16) {
		if len(body) > formattest.MaxFuzzBody {
			return
		}
		whole := readAll(bytes.NewReader(body))
		k := int(cut) % (len(body) + 1)
		if got := readAll(iotest.OneByteReader(bytes.NewReader(body))); !reflect.DeepEqual(got, whole) {
			t.Fatalf("one byte per read of %q: %s", body, formattest.Mismatch(whole, got))
		}
		if got := readAll(io.MultiReader(bytes.NewReader(body[:k]), bytes.NewReader(body[k:]))); !reflect.DeepEqual(got, whole) {
			t.Fatalf("cut at byte %d of %q: %s", k, body, formattest.Mismatch(whole, got))
		}
	})
}
