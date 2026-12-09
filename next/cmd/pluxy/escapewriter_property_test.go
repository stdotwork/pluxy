package main

import (
	"bytes"
	"fmt"
	"io"
	"math/rand/v2"
	"regexp"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"
)

var keptCSI = regexp.MustCompile("^\x1b\\[(?:[0-9;]{0,32}m|[0-9]{0,32}K)")

func hidesText(r rune) bool {
	return (r >= 0x80 && r <= 0x9f) || unicode.Is(unicode.Cf, r) || r == '\u2028' || r == '\u2029'
}

func firstUnsafe(s string, live, escapeWhitespace bool) int {
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == utf8.RuneError && size == 1:
			return i
		case r == '\n' || r == '\t' || (live && r == '\r'):
			if escapeWhitespace {
				return i
			}
		case r == 0x1b:
			m := keptCSI.FindString(s[i:])
			if !live || m == "" {
				return i
			}
			i += len(m)
			continue
		case r < 0x20 || r == 0x7f, hidesText(r):
			return i
		}
		i += size
	}
	return -1
}

func referenceTableCell(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == utf8.RuneError && size == 1, r < 0x20, r == 0x7f:
			fmt.Fprintf(&b, `\x%02x`, s[i])
		case hidesText(r):
			if r <= 0xffff {
				fmt.Fprintf(&b, `\u%04x`, r)
			} else {
				fmt.Fprintf(&b, `\U%08x`, r)
			}
		default:
			b.WriteString(s[i : i+size])
		}
		i += size
	}
	return b.String()
}

func escapeInChunks(t *testing.T, s string, live, escapeWhitespace bool, size int) string {
	t.Helper()
	var b bytes.Buffer
	w := &escapeWriter{w: &b, live: live, escapeWhitespace: escapeWhitespace}
	if size <= 0 {
		size = max(len(s), 1)
	}
	for i := 0; i < len(s); i += size {
		chunk := s[i:min(i+size, len(s))]
		if n, err := io.WriteString(w, chunk); n != len(chunk) || err != nil {
			t.Fatalf("Write(%q) = %d, %v", chunk, n, err)
		}
	}
	if err := w.flush(); err != nil {
		t.Fatalf("flush: %v", err)
	}
	return b.String()
}

func checkEscapeWriter(t *testing.T, in string, live, escapeWhitespace bool, size int) {
	t.Helper()
	whole := escapeInChunks(t, in, live, escapeWhitespace, 0)
	if got := escapeInChunks(t, in, live, escapeWhitespace, size); got != whole {
		t.Fatalf("live=%t whitespace=%t input %q: chunks of %d gave %q, one write gave %q", live, escapeWhitespace, in, size, got, whole)
	}
	if at := firstUnsafe(whole, live, escapeWhitespace); at >= 0 {
		t.Fatalf("live=%t whitespace=%t input %q: output %q keeps a control at byte %d", live, escapeWhitespace, in, whole, at)
	}
	if again := escapeInChunks(t, whole, live, escapeWhitespace, 0); again != whole {
		t.Fatalf("live=%t whitespace=%t input %q: output %q escapes again to %q", live, escapeWhitespace, in, whole, again)
	}
	if firstUnsafe(in, live, escapeWhitespace) < 0 && whole != in {
		t.Fatalf("live=%t whitespace=%t: safe input %q came out as %q", live, escapeWhitespace, in, whole)
	}
	if !live && escapeWhitespace {
		if want := referenceTableCell(in); whole != want {
			t.Fatalf("input %q: got %q, reference %q", in, whole, want)
		}
		if got := escapeTableCell(in); got != whole {
			t.Fatalf("escapeTableCell(%q) = %q, writer gave %q", in, got, whole)
		}
	}
}

func escapeSeeds() []string {
	return []string{
		"", "plain text", foreignSample, foreignLiveSample,
		"a\x1b]0;title\x07\x1b[2J\xc2\x9b\n\t\v\f\r\x7f\xff\xc3",
		"a\u202eb\u2066c\u200bd\u200de\ufefff\u00adg\u2028h\u2029i\U000e0001j é 日本語 🔥",
		"p\x1b[0mq\x1b[1;32mr\x1b[Ks\x1b[2Kt\ru\x1b[2Jv\x1b]0;x\x07w\x1b\x1b[1mz\u009b\xe2\x80\xae",
		"\x1b[31;m", "\x1b[;m", "\x1b[1;K", "\x1b[?25h", "\x1b[31", "\x1b", "\x1bc", "\x07\x08\x0b\x0c",
		"\x1b[" + strings.Repeat("1", 33) + "m", "\x1b[" + strings.Repeat("1", 32) + "m",
		"a\r\x1b[31m", "x\xe2\x80", "\xf0\x9f", "\xed\xa0\x80", "\xc0\xaf", "a\r\nb\rc\n",
	}
}

func TestEscapeWriterSeeds(t *testing.T) {
	for _, in := range escapeSeeds() {
		for mode := range 4 {
			for _, size := range []int{0, 1, 2, 3, 5, 8} {
				checkEscapeWriter(t, in, mode&1 != 0, mode&2 != 0, size)
			}
		}
	}
}

func TestEscapeWriterRandomText(t *testing.T) {
	pieces := []string{
		"a", "Z", " ", "~", "\\", "x1b", "[", "]", "?", ";", "0", "1", "31", "2", "m", "K", "J", "\x1b", "\x1b[", "\x1b[3", "\x1b[1;2",
		"\n", "\r", "\r\n", "\t", "\v", "\f", "\x00", "\x07", "\x08", "\x7f", "\x9b", "\xc2\x9b", "\xc2\x80", "\xc2\x9f", "\xc2\xa0",
		"\xe2\x80", "\xe2\x80\xae", "\xe2\x80\xa8", "\xe2\x80\xa9", "\xef\xbb\xbf", "\xf3\xa0\x80\x81", "\xf0\x9f\x94\xa5", "é", "日", "\xff", "\xc3", "\xed\xa0\x80",
		strings.Repeat("1", 32), strings.Repeat(";", 33),
	}
	rng := rand.New(rand.NewPCG(1, 2))
	for range 3000 {
		var b strings.Builder
		for range rng.IntN(24) {
			b.WriteString(pieces[rng.IntN(len(pieces))])
		}
		checkEscapeWriter(t, b.String(), rng.IntN(2) == 0, rng.IntN(2) == 0, rng.IntN(9))
	}
}

func FuzzEscapeWriter(f *testing.F) {
	for _, in := range escapeSeeds() {
		for mode := range uint8(4) {
			f.Add(in, mode, uint8(0))
			f.Add(in, mode, uint8(3))
		}
	}
	f.Fuzz(func(t *testing.T, in string, mode, size uint8) {
		in = in[:min(len(in), 4096)]
		checkEscapeWriter(t, in, mode&1 != 0, mode&2 != 0, int(size)%17)
	})
}
