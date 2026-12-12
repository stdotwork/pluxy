package protocol

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"strings"
	"testing"
)

func declaring(n uint32, body string) io.Reader {
	var head [4]byte
	binary.BigEndian.PutUint32(head[:], n)
	return io.MultiReader(bytes.NewReader(head[:]), strings.NewReader(body))
}

func TestAFrameThatDeclaresMoreThanItSendsAllocatesWhatArrived(t *testing.T) {
	const limit = 8 << 20
	for name, read := range map[string]func(io.Reader) error{
		"ReadFrame": func(r io.Reader) error { var v map[string]any; return ReadFrame(r, &v) },
		"FrameReader": func(r io.Reader) error {
			var v map[string]any
			return NewFrameReader(r).Read(&v)
		},
	} {
		t.Run(name, func(t *testing.T) {
			var err error
			got := allocated(func() { err = read(declaring(MaxFrame, `{"a":1}`)) })
			if !errors.Is(err, io.ErrUnexpectedEOF) {
				t.Fatalf("a frame cut short = %v, want io.ErrUnexpectedEOF", err)
			}
			if got > limit {
				t.Errorf("reading a frame that declared %d bytes and sent 7 allocated %d bytes, want at most %d", MaxFrame, got, limit)
			}
		})
	}
}

func TestAFrameOfSeveralChunksReadsWhole(t *testing.T) {
	text := strings.Repeat("x", 5<<20+17)
	var buf bytes.Buffer
	if err := WriteFrame(&buf, map[string]string{"text": text}); err != nil {
		t.Fatal(err)
	}
	wire := buf.Bytes()
	for name, read := range map[string]func(io.Reader, *map[string]string) error{
		"ReadFrame":   func(r io.Reader, v *map[string]string) error { return ReadFrame(r, v) },
		"FrameReader": func(r io.Reader, v *map[string]string) error { return NewFrameReader(r).Read(v) },
	} {
		var v map[string]string
		if err := read(bytes.NewReader(wire), &v); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if v["text"] != text {
			t.Errorf("%s: the text came back changed", name)
		}
	}
}

func TestAFrameUpToTwiceTheChunkIsAllocatedInOneStep(t *testing.T) {
	for _, tc := range []struct{ have, n, want int }{
		{0, 300, 300}, {4096, 64 << 10, 64 << 10}, {4096, 2 * readChunk, 2 * readChunk},
		{0, 2*readChunk + 1, readChunk}, {readChunk, 8 * readChunk, 2 * readChunk}, {4 * readChunk, 5 * readChunk, 5 * readChunk},
	} {
		if got := chunkFor(tc.have, tc.n); got != tc.want {
			t.Errorf("chunkFor(%d, %d) = %d, want %d", tc.have, tc.n, got, tc.want)
		}
	}
}
