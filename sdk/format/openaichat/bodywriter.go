package openaichat

import (
	"encoding/json"
	"math/bits"
	"unicode/utf8"
)

const hexDigits = "0123456789abcdef"

// encoding/json writes an invalid UTF-8 byte as \ufffd before Go 1.27 and as a raw U+FFFD from Go 1.27 (https://go.dev/doc/go1.27#jsonv2).
var invalidByte = func() []byte {
	b, _ := json.Marshal("\xff")
	return b[1 : len(b)-1]
}()

var escapeClass = func() (t [256]uint8) {
	for b := range t {
		switch {
		case b >= utf8.RuneSelf:
			t[b] = 2
		case b < 0x20, b == '"', b == '\\', b == '<', b == '>', b == '&':
			t[b] = 1
		}
	}
	return t
}()

const (
	ones  = 0x0101010101010101
	highs = 0x8080808080808080
)

func plainEnd(s string, i int) int {
	for ; i+8 <= len(s); i += 8 {
		w := s[i : i+8]
		x := uint64(w[0]) | uint64(w[1])<<8 | uint64(w[2])<<16 | uint64(w[3])<<24 |
			uint64(w[4])<<32 | uint64(w[5])<<40 | uint64(w[6])<<48 | uint64(w[7])<<56
		control := x - ' '*ones
		quote, backslash, ampersand := (x^'"'*ones)-ones, (x^'\\'*ones)-ones, (x^'&'*ones)-ones
		angle := (x | ('<'^'>')*ones ^ '>'*ones) - ones
		if t := (x | control | quote | backslash | ampersand | angle) & highs; t != 0 {
			return i + bits.TrailingZeros64(t)/8
		}
	}
	for i < len(s) && escapeClass[s[i]] == 0 {
		i++
	}
	return i
}

func appendString(dst []byte, s string) []byte {
	dst = append(dst, '"')
	start := 0
	for i := 0; i < len(s); {
		if i = plainEnd(s, i); i == len(s) {
			break
		}
		b := s[i]
		switch escapeClass[b] {
		case 1:
			dst = append(dst, s[start:i]...)
			switch b {
			case '\\', '"':
				dst = append(dst, '\\', b)
			case '\b':
				dst = append(dst, '\\', 'b')
			case '\f':
				dst = append(dst, '\\', 'f')
			case '\n':
				dst = append(dst, '\\', 'n')
			case '\r':
				dst = append(dst, '\\', 'r')
			case '\t':
				dst = append(dst, '\\', 't')
			default:
				dst = append(dst, '\\', 'u', '0', '0', hexDigits[b>>4], hexDigits[b&0xF])
			}
			i++
		default:
			c, size := utf8.DecodeRuneInString(s[i:])
			switch {
			case c == utf8.RuneError && size == 1:
				dst = append(dst, s[start:i]...)
				dst = append(dst, invalidByte...)
			case c == '\u2028' || c == '\u2029':
				dst = append(dst, s[start:i]...)
				dst = append(dst, '\\', 'u', '2', '0', '2', hexDigits[c&0xF])
			default:
				i += size
				continue
			}
			i += size
		}
		start = i
	}
	dst = append(dst, s[start:]...)
	return append(dst, '"')
}

func quoted(s string) int { return len(s) + len(s)/16 + 2 }

func appendRaw(dst []byte, b json.RawMessage) []byte {
	if b == nil {
		return append(dst, "null"...)
	}
	return append(dst, b...)
}

func appendList(dst []byte, items []json.RawMessage) []byte {
	dst = append(dst, '[')
	for i, it := range items {
		if i > 0 {
			dst = append(dst, ',')
		}
		dst = appendRaw(dst, it)
	}
	return append(dst, ']')
}

func partJSON(p outPart, raw json.RawMessage) json.RawMessage {
	if len(raw) > 0 {
		return marshal(p, raw)
	}
	n := 64 + len(p.Type)
	if p.Text != nil {
		n += quoted(*p.Text)
	}
	if v := p.ImageURL; v != nil {
		n += quoted(v.URL) + quoted(v.Detail) + 32
	}
	if v := p.File; v != nil {
		n += quoted(v.FileID) + quoted(v.FileData) + quoted(v.Filename) + 64
	}
	if v := p.InputAudio; v != nil {
		n += quoted(v.Data) + quoted(v.Format) + 32
	}
	b := make([]byte, 0, n)
	b = append(b, `{"type":`...)
	b = appendString(b, p.Type)
	if p.Text != nil {
		b = append(b, `,"text":`...)
		b = appendString(b, *p.Text)
	}
	if v := p.ImageURL; v != nil {
		b = append(b, `,"image_url":{"url":`...)
		b = appendString(b, v.URL)
		if v.Detail != "" {
			b = append(b, `,"detail":`...)
			b = appendString(b, v.Detail)
		}
		b = append(b, '}')
	}
	if v := p.File; v != nil {
		b = append(b, `,"file":{`...)
		sep := ""
		for _, f := range [...]struct{ key, val string }{{`"file_id":`, v.FileID}, {`"file_data":`, v.FileData}, {`"filename":`, v.Filename}} {
			if f.val != "" {
				b = append(append(b, sep...), f.key...)
				b = appendString(b, f.val)
				sep = ","
			}
		}
		b = append(b, '}')
	}
	if v := p.InputAudio; v != nil {
		b = append(b, `,"input_audio":{"data":`...)
		b = appendString(b, v.Data)
		if v.Format != "" {
			b = append(b, `,"format":`...)
			b = appendString(b, v.Format)
		}
		b = append(b, '}')
	}
	return append(b, '}')
}

func chatToolCallJSON(tc chatToolCall, raw json.RawMessage) json.RawMessage {
	if len(raw) > 0 {
		return marshal(tc, raw)
	}
	b := make([]byte, 0, 96+quoted(tc.ID)+quoted(tc.Type)+quoted(tc.Function.Name)+quoted(tc.Function.Arguments))
	b = append(b, `{"id":`...)
	b = appendString(b, tc.ID)
	b = append(b, `,"type":`...)
	b = appendString(b, tc.Type)
	b = append(b, `,"function":{"name":`...)
	b = appendString(b, tc.Function.Name)
	b = append(b, `,"arguments":`...)
	b = appendString(b, tc.Function.Arguments)
	return append(b, "}}"...)
}

func customToolCallJSON(tc customToolCall, raw json.RawMessage) json.RawMessage {
	if len(raw) > 0 {
		return marshal(tc, raw)
	}
	b := make([]byte, 0, 96+quoted(tc.ID)+quoted(tc.Type)+quoted(tc.Custom.Name)+quoted(tc.Custom.Input))
	b = append(b, `{"id":`...)
	b = appendString(b, tc.ID)
	b = append(b, `,"type":`...)
	b = appendString(b, tc.Type)
	b = append(b, `,"custom":{"name":`...)
	b = appendString(b, tc.Custom.Name)
	b = append(b, `,"input":`...)
	b = appendString(b, tc.Custom.Input)
	return append(b, "}}"...)
}

func knownContent(c any) bool {
	switch c.(type) {
	case nil, string, *string, []json.RawMessage:
		return true
	}
	return false
}

func appendMessage(dst []byte, m *outMessage) []byte {
	if len(m.raw) > 0 || len(m.ReasoningDetails) > 0 || !knownContent(m.Content) {
		return appendRaw(dst, marshal(m, m.raw))
	}
	dst = append(dst, `{"role":`...)
	dst = appendString(dst, m.Role)
	switch c := m.Content.(type) {
	case string:
		dst = append(dst, `,"content":`...)
		dst = appendString(dst, c)
	case *string:
		dst = append(dst, `,"content":`...)
		if c == nil {
			dst = append(dst, "null"...)
		} else {
			dst = appendString(dst, *c)
		}
	case []json.RawMessage:
		dst = append(dst, `,"content":`...)
		if c == nil {
			dst = append(dst, "null"...)
		} else {
			dst = appendList(dst, c)
		}
	}
	if m.ReasoningContent != "" {
		dst = append(dst, `,"reasoning_content":`...)
		dst = appendString(dst, m.ReasoningContent)
	}
	if m.Reasoning != "" {
		dst = append(dst, `,"reasoning":`...)
		dst = appendString(dst, m.Reasoning)
	}
	if len(m.ToolCalls) > 0 {
		dst = append(dst, `,"tool_calls":`...)
		dst = appendList(dst, m.ToolCalls)
	}
	if m.ToolCallID != "" {
		dst = append(dst, `,"tool_call_id":`...)
		dst = appendString(dst, m.ToolCallID)
	}
	return append(dst, '}')
}

func (m *outMessage) size() int {
	n := 64 + len(m.Role) + len(m.raw) + quoted(m.ReasoningContent) + quoted(m.Reasoning) + quoted(m.ToolCallID)
	switch c := m.Content.(type) {
	case string:
		n += quoted(c)
	case *string:
		if c != nil {
			n += quoted(*c)
		}
	case []json.RawMessage:
		for _, p := range c {
			n += len(p) + 1
		}
	}
	for _, c := range m.ToolCalls {
		n += len(c) + 1
	}
	return n
}

func encodeBodyFast(out *outRequest, msgs []*outMessage) ([]byte, error) {
	head, err := json.Marshal(out.tailHead)
	if err != nil {
		return nil, err
	}
	rest, err := json.Marshal(out.tailRest)
	if err != nil {
		return nil, err
	}
	size := 64 + quoted(out.Model) + len(head) + len(rest)
	for _, m := range msgs {
		size += m.size() + 1
	}
	for _, t := range out.Tools {
		size += len(t) + 1
	}
	b := make([]byte, 0, size)
	b = append(b, `{"model":`...)
	b = appendString(b, out.Model)
	b = append(b, `,"messages":[`...)
	for i, m := range msgs {
		if i > 0 {
			b = append(b, ',')
		}
		b = appendMessage(b, m)
	}
	b = append(b, `],`...)
	b = append(b, head[1:len(head)-1]...)
	if len(out.Tools) > 0 {
		b = append(b, `,"tools":`...)
		b = appendList(b, out.Tools)
	}
	if len(rest) > len("{}") {
		b = append(b, ',')
		b = append(b, rest[1:len(rest)-1]...)
	}
	return append(b, '}'), nil
}
