package server

import (
	"strings"
	"testing"
)

var sseLineEnds = strings.NewReplacer("\r\n", "\n", "\r", "\n")

func sseModelAtBoundary(stream string) bool {
	lines := sseLineEnds.Replace(stream)
	if lines == "" {
		return true
	}
	if !strings.HasSuffix(lines, "\n") {
		return false
	}
	body := strings.TrimSuffix(lines, "\n")
	return body[strings.LastIndexByte(body, '\n')+1:] == ""
}

func checkSSEFramingPieces(t *testing.T, pieces []string) {
	t.Helper()
	var f sseFraming
	var seen strings.Builder
	for _, p := range pieces {
		f.note([]byte(p))
		seen.WriteString(p)
		if got, want := f.atBoundary(), sseModelAtBoundary(seen.String()); got != want {
			t.Fatalf("pieces %q: after %q at boundary %t, want %t", pieces, seen.String(), got, want)
		}
	}
}

func bytePieces(s string) []string {
	out := make([]string, len(s))
	for i := range s {
		out[i] = s[i : i+1]
	}
	return out
}

func TestSSEFramingEveryShortStream(t *testing.T) {
	t.Parallel()
	alphabet := []byte{'a', '\r', '\n'}
	streams := []string{""}
	for n := 0; n < 8; n++ {
		for _, s := range streams {
			if len(s) != n {
				continue
			}
			for _, c := range alphabet {
				streams = append(streams, s+string(c))
			}
		}
	}
	for _, s := range streams {
		checkSSEFramingPieces(t, bytePieces(s))
		checkSSEFramingPieces(t, []string{s})
		for cut := 1; cut < len(s); cut++ {
			checkSSEFramingPieces(t, []string{s[:cut], s[cut:]})
		}
	}
}

func FuzzSSEFraming(f *testing.F) {
	for _, pieces := range [][]string{
		nil,
		{"data: x\n\n"},
		{"data: x\n"},
		{"data: x\r\n\r\n"},
		{"data: x\r\n\r"},
		{"data: x\r", "\n", "\r\n"},
		{"data: x\r", "\n"},
		{"data: x\n\n", "da"},
		{": c\n\n"},
	} {
		f.Add(strings.Join(pieces, "\x00"))
	}
	f.Fuzz(func(t *testing.T, input string) {
		input = input[:min(len(input), 512)]
		pieces := strings.Split(input, "\x00")
		checkSSEFramingPieces(t, pieces)
		checkSSEFramingPieces(t, bytePieces(strings.Join(pieces, "")))
	})
}
