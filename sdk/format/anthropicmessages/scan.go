package anthropicmessages

import (
	"bytes"

	"github.com/stdotwork/pluxy/internal/jsonscan"
)

func skipSpace(data []byte, i int) int {
	for i < len(data) && (data[i] == ' ' || data[i] == '\t' || data[i] == '\n' || data[i] == '\r') {
		i++
	}
	return i
}

func stringEnd(data []byte, i int) int {
	for i++; i < len(data); {
		j := bytes.IndexByte(data[i:], '"')
		if j < 0 {
			return -1
		}
		q := i + j
		n := 0
		for k := q - 1; k >= i && data[k] == '\\'; k-- {
			n++
		}
		if n%2 == 0 {
			return q + 1
		}
		i = q + 1
	}
	return -1
}

func valueEnd(data []byte, i int) int {
	if i >= len(data) {
		return -1
	}
	switch data[i] {
	case '"':
		return stringEnd(data, i)
	case '{', '[':
		depth := 0
		for i < len(data) {
			switch data[i] {
			case '"':
				if i = stringEnd(data, i); i < 0 {
					return -1
				}
				continue
			case '{', '[':
				depth++
			case '}', ']':
				if depth--; depth == 0 {
					return i + 1
				}
			}
			i++
		}
		return -1
	}
	for i < len(data) && data[i] != ',' && data[i] != '}' && data[i] != ']' && data[i] != ' ' && data[i] != '\t' && data[i] != '\n' && data[i] != '\r' {
		i++
	}
	return i
}

type cursor struct {
	data []byte
	i    int
}

func (c *cursor) peek() byte {
	if c.i = skipSpace(c.data, c.i); c.i < len(c.data) {
		return c.data[c.i]
	}
	return 0
}

func (c *cursor) open(b byte) bool {
	if c.peek() != b {
		return false
	}
	c.i++
	return true
}

func (c *cursor) next(closer byte) bool {
	switch c.peek() {
	case closer, 0:
		c.i++
		return false
	case ',':
		c.i++
		return c.peek() != 0
	}
	return true
}

func (c *cursor) key() []byte {
	start := skipSpace(c.data, c.i)
	end := stringEnd(c.data, start)
	if end < 0 {
		c.i = len(c.data)
		return nil
	}
	c.i = end
	if c.peek() == ':' {
		c.i++
	}
	return c.data[start:end]
}

func (c *cursor) value() []byte {
	start := skipSpace(c.data, c.i)
	end := valueEnd(c.data, start)
	if end < 0 {
		c.i = len(c.data)
		return nil
	}
	c.i = end
	return c.data[start:end]
}

func escapedKey(key []byte) bool { return bytes.IndexByte(key, '\\') >= 0 }

func isKey(key []byte, name string) bool {
	return len(key) == len(name)+2 && string(key[1:len(key)-1]) == name
}

func topMembers(body []byte, space []jsonscan.Member) ([]jsonscan.Member, bool) {
	if i := skipSpace(body, 0); i >= len(body) || body[i] != '{' {
		return nil, false
	}
	members := jsonscan.AppendMembers(space, body)
	for _, m := range members {
		if escapedKey(m.Key) {
			return nil, false
		}
	}
	return members, true
}

func topMember(body []byte, name string) ([]byte, bool) {
	var space [16]jsonscan.Member
	members, ok := topMembers(body, space[:0])
	if !ok {
		return nil, false
	}
	var value []byte
	for _, m := range members {
		if isKey(m.Key, name) {
			value = m.Value
		}
	}
	return value, true
}
