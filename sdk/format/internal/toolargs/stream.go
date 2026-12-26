package toolargs

import (
	"bytes"
	"encoding/json"
)

type state uint8

const (
	atStart state = iota
	atKey
	atValue
	inText
	afterValue
	verbatim
)

// Stream repairs the arguments of one call while they arrive. The text of an argument that is a plain
// string passes at once, the others when they are whole, and those under a name the schema does not
// have at the end.
type Stream struct {
	schema  *Schema
	shape   shape
	state   state
	buf     []byte
	scan    scanner
	key     string
	sent    int
	present map[string]bool
	unknown []member
}

func NewStream(s *Schema) *Stream {
	st := &Stream{schema: s, state: verbatim}
	if s != nil {
		st.shape, st.state, st.present = s.shape(), atStart, map[string]bool{}
		if st.shape.props == nil {
			st.state = verbatim
		}
	}
	return st
}

func (s *Stream) Write(delta string) string {
	if s.state == verbatim {
		return delta
	}
	if s.state == atStart && len(s.buf) == 0 && len(delta) > 1 && delta[len(delta)-1] == '}' && json.Valid([]byte(delta)) {
		s.state = verbatim
		return string(s.schema.Repair([]byte(delta)))
	}
	s.buf = append(s.buf, delta...)
	var out bytes.Buffer
	for s.step(&out) {
	}
	return out.String()
}

// Close returns what is still held back of a call that ended before its arguments did.
func (s *Stream) Close() string {
	if s.state == verbatim {
		return ""
	}
	var out bytes.Buffer
	s.giveUp(&out)
	return out.String()
}

func (s *Stream) step(out *bytes.Buffer) bool {
	if s.state != inText && s.state != atValue {
		s.buf = bytes.TrimLeft(s.buf, " \t\r\n")
	}
	if len(s.buf) == 0 {
		return false
	}
	switch s.state {
	case atStart:
		if s.buf[0] != '{' {
			return s.giveUp(out)
		}
		out.WriteByte('{')
		s.buf, s.state = s.buf[1:], atKey
	case atKey:
		if s.buf[0] == '}' && s.sent == 0 && len(s.unknown) == 0 {
			return s.finish(out)
		}
		if s.buf[0] != '"' {
			return s.giveUp(out)
		}
		end := s.scan.end(s.buf)
		if end < 0 {
			return false
		}
		rest := bytes.TrimLeft(s.buf[end:], " \t\r\n")
		if len(rest) == 0 {
			s.scan = scanner{}
			return false
		}
		if rest[0] != ':' || json.Unmarshal(s.buf[:end], &s.key) != nil {
			return s.giveUp(out)
		}
		s.buf, s.state, s.scan = rest[1:], atValue, scanner{}
	case atValue:
		return s.value(out)
	case inText:
		end := s.scan.end(s.buf)
		if end < 0 {
			out.Write(s.buf)
			s.buf, s.scan.at = nil, 0
			return false
		}
		out.Write(s.buf[:end])
		s.buf, s.state, s.scan = s.buf[end:], afterValue, scanner{}
	case afterValue:
		switch s.buf[0] {
		case ',':
			s.buf, s.state = s.buf[1:], atKey
		case '}':
			return s.finish(out)
		default:
			return s.giveUp(out)
		}
	case verbatim:
		out.Write(s.buf)
		s.buf = nil
	}
	return true
}

func (s *Stream) value(out *bytes.Buffer) bool {
	if s.scan == (scanner{}) {
		if s.buf = bytes.TrimLeft(s.buf, " \t\r\n"); len(s.buf) == 0 {
			return false
		}
		if s.buf[0] == '"' && s.shape.declares(s.key) {
			if sh := s.schema.child(s.shape.props[s.key]).shape(); sh.kinds&text != 0 && len(sh.enum) == 0 {
				s.name(out, s.key)
				s.present[s.key], s.state = true, inText
				return true
			}
		}
	}
	end := s.scan.end(s.buf)
	if end < 0 {
		return false
	}
	val := bytes.Clone(s.buf[:end])
	if !json.Valid(val) {
		return s.giveUp(out)
	}
	m := member{s.key, val}
	s.buf, s.state, s.scan = s.buf[end:], afterValue, scanner{}
	if !s.shape.declares(s.key) {
		s.unknown = append(s.unknown, m)
	} else if v, keep, _ := s.schema.fixMember(s.shape, m); keep {
		s.present[s.key] = true
		s.member(out, member{s.key, v})
	}
	return true
}

func (s *Stream) finish(out *bytes.Buffer) bool {
	settled, keep := s.schema.settle(s.shape, s.present, s.unknown)
	for i, m := range settled {
		if keep[i] {
			s.member(out, m)
		}
	}
	s.state, s.unknown = verbatim, nil
	return true
}

func (s *Stream) giveUp(out *bytes.Buffer) bool {
	for _, m := range s.unknown {
		s.member(out, m)
	}
	if s.state == atValue {
		s.name(out, s.key)
	} else if s.state == atKey && s.sent > 0 {
		out.WriteByte(',')
	}
	out.Write(s.buf)
	s.state, s.buf, s.unknown = verbatim, nil, nil
	return false
}

func (s *Stream) name(out *bytes.Buffer, key string) {
	if s.sent > 0 {
		out.WriteByte(',')
	}
	s.sent++
	out.Write(encode(key))
	out.WriteByte(':')
}

func (s *Stream) member(out *bytes.Buffer, m member) {
	s.name(out, m.key)
	out.Write(m.val)
}

type scanner struct {
	at     int
	depth  int
	quoted bool
	escape bool
	inside bool
}

func (s *scanner) end(b []byte) int {
	for ; s.at < len(b); s.at++ {
		c := b[s.at]
		switch {
		case s.escape:
			s.escape = false
		case s.quoted:
			switch c {
			case '\\':
				s.escape = true
			case '"':
				if s.quoted = false; s.depth == 0 {
					s.at++
					return s.at
				}
			}
		case c == '"':
			s.quoted, s.inside = true, true
		case c == '{' || c == '[':
			s.depth++
			s.inside = true
		case c == '}' || c == ']' || c == ',' || c == ' ' || c == '\t' || c == '\n' || c == '\r':
			if s.depth == 0 {
				return s.at
			}
			if c == '}' || c == ']' {
				if s.depth--; s.depth == 0 {
					s.at++
					return s.at
				}
			}
		default:
			s.inside = true
		}
	}
	return -1
}
