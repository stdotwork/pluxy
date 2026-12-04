package sdk

import (
	"strings"
	"unicode/utf8"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

const fitsFrame = protocol.MaxFrame - protocol.FrameHeadroom

func (s *Stream) writeEvent(ev llm.Event) error {
	if len(ev.Raw)+escapedSize(ev.Delta) <= fitsFrame {
		return s.writeFrame(protocol.Reply{Event: ev})
	}
	var rest string
	if splitsDelta(ev.Type) {
		n := pieceLen(ev.Delta, protocol.MaxPiece)
		ev.Delta, rest = ev.Delta[:n], ev.Delta[n:]
	}
	if s.rawParts && len(ev.Raw) > protocol.MaxPiece && len(ev.Raw)+escapedSize(ev.Delta) > fitsFrame {
		for raw := ev.Raw; len(raw) > 0; {
			n := pieceLen(raw, protocol.MaxPiece)
			if err := s.writeFrame(protocol.Reply{Event: llm.Event{Type: llm.EventRawPart, Delta: string(raw[:n])}}); err != nil {
				return err
			}
			raw = raw[n:]
		}
		ev.Raw = nil
	}
	if err := s.writeFrame(protocol.Reply{Event: ev}); err != nil {
		return err
	}
	for len(rest) > 0 {
		n := pieceLen(rest, protocol.MaxPiece)
		if err := s.writeFrame(protocol.Reply{Event: llm.Event{Type: ev.Type, Index: ev.Index, Delta: rest[:n]}}); err != nil {
			return err
		}
		rest = rest[n:]
	}
	return nil
}

func splitsDelta(typ string) bool {
	return typ == llm.EventTextDelta || typ == llm.EventReasoningDelta || typ == llm.EventToolInputDelta
}

func pieceLen[T ~string | ~[]byte](s T, limit int) int {
	if len(s) <= limit {
		return len(s)
	}
	for n := limit; n > limit-utf8.UTFMax; n-- {
		if utf8.RuneStart(s[n]) {
			return n
		}
	}
	return limit
}

var escapeExtra = func() (extra [utf8.RuneSelf]uint8) {
	for c := range utf8.RuneSelf {
		switch {
		case c == '"' || c == '\\' || c == '\b' || c == '\f' || c == '\n' || c == '\r' || c == '\t':
			extra[c] = 1
		case c < 0x20:
			extra[c] = 5
		}
	}
	return extra
}()

func escapedSize(s string) int {
	n := len(s) + 2
	wide := false
	for i := 0; i < len(s); i++ {
		if c := s[i]; c < utf8.RuneSelf {
			n += int(escapeExtra[c])
		} else {
			wide = true
		}
	}
	if !wide {
		return n
	}
	if utf8.ValidString(s) {
		return n + 3*(strings.Count(s, "\u2028")+strings.Count(s, "\u2029"))
	}
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == utf8.RuneError && size == 1:
			n += 5
		case r == '\u2028' || r == '\u2029':
			n += 3
		}
		i += size
	}
	return n
}
