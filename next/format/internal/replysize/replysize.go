package replysize

import (
	"encoding/json"
	"strings"
	"unicode/utf8"
)

type Meter struct {
	built, copied, verbatim int
	isVerbatim              bool
}

func (m *Meter) Built(n int) { m.built += n }

func (m *Meter) Copied(n int) { m.copied += n }

func (m *Meter) Verbatim(n int) { m.verbatim, m.isVerbatim = n, true }

func (m *Meter) NotVerbatim() { m.isVerbatim = false }

func (m *Meter) Size() int {
	if m.isVerbatim {
		return m.verbatim
	}
	return max(m.built, m.copied)
}

var textExtra, jsonExtra = escapeTables()

func escapeTables() (text, raw [256]uint8) {
	for c := range utf8.RuneSelf {
		switch {
		case c == '"' || c == '\\' || c == '\b' || c == '\f' || c == '\n' || c == '\r' || c == '\t':
			text[c] = 1
		case c < 0x20 || c == '<' || c == '>' || c == '&':
			text[c] = 5
		}
	}
	raw['<'], raw['>'], raw['&'] = 5, 5, 5
	return text, raw
}

const lineSeparator, paragraphSeparator = "\u2028", "\u2029"

// encoding/json writes an invalid UTF-8 byte as \ufffd before Go 1.27 and as a raw U+FFFD from Go 1.27 (https://go.dev/doc/go1.27#jsonv2).
var invalidByteExtra = len(invalidByteSpelling()) - 1

func invalidByteSpelling() []byte {
	b, _ := json.Marshal("\xff")
	return b[1 : len(b)-1]
}

func Text(s string) int {
	n := len(s)
	var seen byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		n += int(textExtra[c])
		seen |= c
	}
	if seen < utf8.RuneSelf {
		return n
	}
	if utf8.ValidString(s) {
		return n + 3*(strings.Count(s, lineSeparator)+strings.Count(s, paragraphSeparator))
	}
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == utf8.RuneError && size == 1:
			n += invalidByteExtra
		case r == '\u2028' || r == '\u2029':
			n += 3
		}
		i += size
	}
	return n
}

func JSON[T ~string | ~[]byte](raw T) int {
	n := len(raw)
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		n += int(jsonExtra[c])
		if c == 0xe2 && i+2 < len(raw) && raw[i+1] == 0x80 && raw[i+2]|1 == 0xa9 {
			n += 3
		}
	}
	return n
}
