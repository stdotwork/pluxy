package jsonscan

import (
	"bytes"
	"strings"
	"unicode"
	"unicode/utf8"
)

func EachElement(data []byte, yield func(value []byte) bool) {
	i := skipSpace(data, 0)
	if i >= len(data) || data[i] != '[' {
		return
	}
	for i = skipSpace(data, i+1); i < len(data) && data[i] != ']'; {
		end := skip(data, i)
		if end <= i || !yield(data[i:end:end]) {
			return
		}
		if i = skipSpace(data, end); i >= len(data) || data[i] != ',' {
			return
		}
		i = skipSpace(data, i+1)
	}
}

func Fields(data []byte, keys []string, values [][]byte) bool {
	clear(values)
	i := skipSpace(data, 0)
	if i >= len(data) || data[i] != '{' {
		return false
	}
	for i = skipSpace(data, i+1); i < len(data) && data[i] == '"'; {
		kEnd := skipString(data, i)
		if kEnd-i < 2 {
			return false
		}
		name := data[i+1 : kEnd-1]
		i = skipSpace(data, kEnd)
		if i >= len(data) || data[i] != ':' {
			return false
		}
		i = skipSpace(data, i+1)
		vEnd := skip(data, i)
		if vEnd <= i {
			return false
		}
		for k, key := range keys {
			if len(name) != len(key) && !hasEscapeOrHigh(name) {
				continue
			}
			if string(name) == key {
				if values[k] != nil {
					return false
				}
				values[k] = data[i:vEnd:vEnd]
				continue
			}
			if hasEscapeOrHigh(name) || equalFoldASCII(name, key) {
				return false
			}
		}
		if i = skipSpace(data, vEnd); i >= len(data) || data[i] != ',' {
			return true
		}
		i = skipSpace(data, i+1)
	}
	return true
}

func equalFoldASCII(b []byte, s string) bool {
	if len(b) != len(s) {
		return false
	}
	for i := range len(b) {
		if lowerASCII(b[i]) != lowerASCII(s[i]) {
			return false
		}
	}
	return true
}

func lowerASCII(c byte) byte {
	if 'A' <= c && c <= 'Z' {
		return c + 'a' - 'A'
	}
	return c
}

func hasEscapeOrHigh(b []byte) bool {
	for _, c := range b {
		if c == '\\' || c >= utf8.RuneSelf {
			return true
		}
	}
	return false
}

func SpaceOnly(s []byte) bool {
	s = Trim(s)
	if len(s) < 2 {
		return false
	}
	s = s[1 : len(s)-1]
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == '\\':
			if i+1 >= len(s) {
				return false
			}
			switch s[i+1] {
			case 'n', 't', 'r', 'f':
				i += 2
			case 'u':
				if i+6 > len(s) {
					return false
				}
				var r rune
				for _, h := range s[i+2 : i+6] {
					d, ok := hexDigit(h)
					if !ok {
						return false
					}
					r = r<<4 | d
				}
				if !unicode.IsSpace(r) {
					return false
				}
				i += 6
			default:
				return false
			}
		case c < utf8.RuneSelf:
			if c != ' ' && c != '\t' && c != '\n' && c != '\v' && c != '\f' && c != '\r' {
				return false
			}
			i++
		default:
			r, n := utf8.DecodeRune(s[i:])
			if !unicode.IsSpace(r) {
				return false
			}
			i += n
		}
	}
	return true
}

func MayHold(data []byte, s string) bool {
	if strings.ContainsAny(s, "\"\\/") || bytes.Contains(data, []byte(`"`+s+`"`)) {
		return true
	}
	for i := 0; ; {
		j := bytes.Index(data[i:], []byte(`\u00`))
		if j < 0 || i+j+6 > len(data) {
			return false
		}
		i += j + 4
		hi, okHi := hexDigit(data[i])
		lo, okLo := hexDigit(data[i+1])
		if okHi && okLo && strings.IndexByte(s, byte(hi<<4|lo)) >= 0 {
			return true
		}
	}
}

func PlainString(v []byte) ([]byte, bool) {
	v = Trim(v)
	if len(v) < 2 || v[0] != '"' {
		return nil, false
	}
	s := v[1 : len(v)-1]
	if hasEscapeOrHigh(s) {
		return nil, false
	}
	return s, true
}
