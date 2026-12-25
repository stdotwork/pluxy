package jsonscan

import (
	"bytes"
	"encoding/binary"
	"math/bits"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

const maxDepth = 10000

func Valid(data []byte) bool { return validWithin(data, 0) }

func validWithin(data []byte, enclosing int) bool {
	i := skipSpace(data, 0)
	end := valueEnd(data, i, enclosing+1, nil)
	return end >= 0 && skipSpace(data, end) == len(data)
}

type Member struct {
	Key, Value []byte
	Start, End int
}

type Span struct{ Start, End int }

func Object(data []byte) ([]Member, bool) { return AppendObject(nil, data) }

func AppendObject(dst []Member, data []byte) ([]Member, bool) {
	i := skipSpace(data, 0)
	if i >= len(data) || data[i] != '{' {
		return nil, false
	}
	members := dst
	i = skipSpace(data, i+1)
	if i < len(data) && data[i] == '}' {
		return members, skipSpace(data, i+1) == len(data)
	}
	for {
		if i >= len(data) || data[i] != '"' {
			return nil, false
		}
		kEnd := stringEnd(data, i)
		if kEnd < 0 {
			return nil, false
		}
		key := data[i:kEnd:kEnd]
		i = skipSpace(data, kEnd)
		if i >= len(data) || data[i] != ':' {
			return nil, false
		}
		i = skipSpace(data, i+1)
		vEnd := valueEnd(data, i, 2, nil)
		if vEnd < 0 {
			return nil, false
		}
		members = append(members, Member{Key: key, Value: data[i:vEnd:vEnd], Start: i, End: vEnd})
		i = skipSpace(data, vEnd)
		if i >= len(data) {
			return nil, false
		}
		switch data[i] {
		case ',':
			i = skipSpace(data, i+1)
		case '}':
			if skipSpace(data, i+1) != len(data) {
				return nil, false
			}
			return members, true
		default:
			return nil, false
		}
	}
}

func Array(data []byte) ([][]byte, bool) {
	var elems [][]byte
	if !eachElement(data, func(start, end int) { elems = append(elems, data[start:end:end]) }) {
		return nil, false
	}
	return elems, true
}

func ArraySpans(data []byte) ([]Span, bool) {
	var spans []Span
	if !eachElement(data, func(start, end int) { spans = append(spans, Span{start, end}) }) {
		return nil, false
	}
	return spans, true
}

func eachElement(data []byte, each func(start, end int)) bool {
	i := skipSpace(data, 0)
	if i >= len(data) || data[i] != '[' {
		return false
	}
	i = skipSpace(data, i+1)
	if i < len(data) && data[i] == ']' {
		return skipSpace(data, i+1) == len(data)
	}
	for {
		end := valueEnd(data, i, 2, nil)
		if end < 0 {
			return false
		}
		each(i, end)
		i = skipSpace(data, end)
		if i >= len(data) {
			return false
		}
		switch data[i] {
		case ',':
			i = skipSpace(data, i+1)
		case ']':
			return skipSpace(data, i+1) == len(data)
		default:
			return false
		}
	}
}

func members(data []byte) []Member { return AppendMembers(nil, data) }

func AppendMembers(dst []Member, data []byte) []Member {
	i := skipSpace(data, 0)
	if i >= len(data) || data[i] != '{' {
		return dst
	}
	ms := dst
	for i = skipSpace(data, i+1); i < len(data) && data[i] == '"'; {
		kEnd := skipString(data, i)
		key := data[i:kEnd:kEnd]
		i = skipSpace(data, kEnd)
		if i >= len(data) || data[i] != ':' {
			return ms
		}
		i = skipSpace(data, i+1)
		vEnd := skip(data, i)
		ms = append(ms, Member{Key: key, Value: data[i:vEnd:vEnd], Start: i, End: vEnd})
		if i = skipSpace(data, vEnd); i >= len(data) || data[i] != ',' {
			return ms
		}
		i = skipSpace(data, i+1)
	}
	return ms
}

func elements(data []byte) [][]byte {
	i := skipSpace(data, 0)
	if i >= len(data) || data[i] != '[' {
		return nil
	}
	var es [][]byte
	i = skipSpace(data, i+1)
	if i < len(data) && data[i] == ']' {
		return [][]byte{}
	}
	for i < len(data) {
		end := skip(data, i)
		if end <= i {
			return es
		}
		es = append(es, data[i:end:end])
		if i = skipSpace(data, end); i >= len(data) || data[i] != ',' {
			return es
		}
		i = skipSpace(data, i+1)
	}
	return es
}

func skip(data []byte, i int) int {
	depth := 0
	for i < len(data) {
		switch data[i] {
		case '"':
			i = skipString(data, i)
		case '{', '[':
			depth++
			i++
		case '}', ']':
			depth--
			i++
		default:
			i++
			if depth == 0 {
				for i < len(data) && !isSpace(data[i]) && data[i] != ',' && data[i] != '}' && data[i] != ']' {
					i++
				}
				return i
			}
			continue
		}
		if depth <= 0 {
			return i
		}
	}
	return len(data)
}

func skipString(data []byte, i int) int {
	for i++; i < len(data); {
		j := bytes.IndexByte(data[i:], '"')
		if j < 0 {
			return len(data)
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
	return len(data)
}

func AppendCompact(dst, src []byte, enclosing int) ([]byte, bool) {
	c := compactor{dst: dst}
	start := c.space(src, 0)
	end := valueEnd(src, start, enclosing+1, &c)
	if end < 0 || c.space(src, end) != len(src) {
		return dst, false
	}
	return append(c.dst, src[c.kept:]...), true
}

type compactor struct {
	dst  []byte
	kept int
}

func (c *compactor) space(data []byte, i int) int {
	if i >= len(data) || !isSpace(data[i]) {
		return i
	}
	return c.drop(data, i)
}

func (c *compactor) drop(data []byte, i int) int {
	end := skipSpace(data, i)
	if c != nil {
		c.dst = append(c.dst, data[c.kept:i]...)
		c.kept = end
	}
	return end
}

func Trim(data []byte) []byte {
	i := skipSpace(data, 0)
	j := len(data)
	for j > i && isSpace(data[j-1]) {
		j--
	}
	return data[i:j:j]
}

func Unquote(s []byte) (text string, ok bool) {
	if len(s) < 2 {
		return "", false
	}
	s = s[1 : len(s)-1]
	i := bytes.IndexByte(s, '\\')
	if !utf8.Valid(s) {
		return "", false
	}
	if i < 0 {
		return string(s), true
	}
	var b strings.Builder
	b.Grow(len(s))
	for i >= 0 {
		b.Write(s[:i])
		if i+1 >= len(s) {
			return "", false
		}
		switch c := s[i+1]; c {
		case '"', '\\', '/':
			b.WriteByte(c)
			s = s[i+2:]
		case 'b':
			b.WriteByte('\b')
			s = s[i+2:]
		case 'f':
			b.WriteByte('\f')
			s = s[i+2:]
		case 'n':
			b.WriteByte('\n')
			s = s[i+2:]
		case 'r':
			b.WriteByte('\r')
			s = s[i+2:]
		case 't':
			b.WriteByte('\t')
			s = s[i+2:]
		case 'u':
			if i+6 > len(s) {
				return "", false
			}
			r := rune(0)
			for _, h := range s[i+2 : i+6] {
				d, ok := hexDigit(h)
				if !ok {
					return "", false
				}
				r = r<<4 | d
			}
			s = s[i+6:]
			if utf16.IsSurrogate(r) {
				lo, ok := hex4(s)
				pair := utf16.DecodeRune(r, lo)
				if !ok || pair == utf8.RuneError {
					return "", false
				}
				r = pair
				s = s[6:]
			}
			b.WriteRune(r)
		default:
			return "", false
		}
		i = bytes.IndexByte(s, '\\')
	}
	b.Write(s)
	return b.String(), true
}

func IsString(v []byte) bool { return len(v) > 0 && v[0] == '"' }

func IsPlainString(v []byte) bool { return IsString(v) && bytes.IndexByte(v, '\\') < 0 }

func FieldValue(members []Member, name string) (value []byte, known bool) {
	for _, m := range members {
		key := m.Key[1 : len(m.Key)-1]
		if !plainASCII(key) {
			return nil, false
		}
		if asciiEqualFold(key, name) {
			if value != nil {
				return nil, false
			}
			value = m.Value
		}
	}
	return value, true
}

func MayHaveMember(data []byte, name string) bool {
	var space [32]Member
	value, known := FieldValue(AppendMembers(space[:0], data), name)
	return !known || value != nil
}

func plainASCII(s []byte) bool {
	for _, c := range s {
		if c >= utf8.RuneSelf || c == '\\' {
			return false
		}
	}
	return true
}

func asciiEqualFold(s []byte, t string) bool {
	if len(s) != len(t) {
		return false
	}
	for i := range len(s) {
		if asciiLower(s[i]) != asciiLower(t[i]) {
			return false
		}
	}
	return true
}

func asciiLower(c byte) byte {
	if 'A' <= c && c <= 'Z' {
		return c + 'a' - 'A'
	}
	return c
}

func IsNull(v []byte) bool { return len(v) > 0 && v[0] == 'n' }

func isSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' }

func skipSpace(data []byte, i int) int {
	for i < len(data) && isSpace(data[i]) {
		i++
	}
	return i
}

func valueEnd(data []byte, i, depth int, c *compactor) int {
	if i >= len(data) {
		return -1
	}
	switch b := data[i]; {
	case b == '"':
		return stringEnd(data, i)
	case b == '{':
		if depth > maxDepth {
			return -1
		}
		i = c.space(data, i+1)
		if i < len(data) && data[i] == '}' {
			return i + 1
		}
		for {
			if i >= len(data) || data[i] != '"' {
				return -1
			}
			if i = stringEnd(data, i); i < 0 {
				return -1
			}
			i = c.space(data, i)
			if i >= len(data) || data[i] != ':' {
				return -1
			}
			if i = valueEnd(data, c.space(data, i+1), depth+1, c); i < 0 {
				return -1
			}
			i = c.space(data, i)
			if i >= len(data) {
				return -1
			}
			switch data[i] {
			case ',':
				i = c.space(data, i+1)
			case '}':
				return i + 1
			default:
				return -1
			}
		}
	case b == '[':
		if depth > maxDepth {
			return -1
		}
		i = c.space(data, i+1)
		if i < len(data) && data[i] == ']' {
			return i + 1
		}
		for {
			if i = valueEnd(data, i, depth+1, c); i < 0 {
				return -1
			}
			i = c.space(data, i)
			if i >= len(data) {
				return -1
			}
			switch data[i] {
			case ',':
				i = c.space(data, i+1)
			case ']':
				return i + 1
			default:
				return -1
			}
		}
	case b == 't':
		return literalEnd(data, i, "true")
	case b == 'f':
		return literalEnd(data, i, "false")
	case b == 'n':
		return literalEnd(data, i, "null")
	case b == '-' || '0' <= b && b <= '9':
		return numberEnd(data, i)
	}
	return -1
}

func literalEnd(data []byte, i int, lit string) int {
	if len(data)-i < len(lit) || string(data[i:i+len(lit)]) != lit {
		return -1
	}
	return i + len(lit)
}

func isDigit(c byte) bool { return '0' <= c && c <= '9' }

func numberEnd(data []byte, i int) int {
	if data[i] == '-' {
		i++
	}
	switch {
	case i >= len(data):
		return -1
	case data[i] == '0':
		i++
	case isDigit(data[i]):
		for i++; i < len(data) && isDigit(data[i]); i++ {
		}
	default:
		return -1
	}
	if i < len(data) && data[i] == '.' {
		i++
		if i >= len(data) || !isDigit(data[i]) {
			return -1
		}
		for i++; i < len(data) && isDigit(data[i]); i++ {
		}
	}
	if i < len(data) && (data[i] == 'e' || data[i] == 'E') {
		i++
		if i < len(data) && (data[i] == '+' || data[i] == '-') {
			i++
		}
		if i >= len(data) || !isDigit(data[i]) {
			return -1
		}
		for i++; i < len(data) && isDigit(data[i]); i++ {
		}
	}
	return i
}

var plain = func() (t [256]bool) {
	for c := 0x20; c < 256; c++ {
		t[c] = c != '"' && c != '\\'
	}
	return t
}()

func stringEnd(data []byte, i int) int {
	i++
	for {
		i = plainEnd(data, i)
		if i >= len(data) {
			return -1
		}
		switch data[i] {
		case '"':
			return i + 1
		case '\\':
			if i+1 >= len(data) {
				return -1
			}
			switch data[i+1] {
			case '"', '\\', '/', 'b', 'f', 'n', 'r', 't':
				i += 2
			case 'u':
				if i+6 > len(data) {
					return -1
				}
				for _, h := range data[i+2 : i+6] {
					if _, ok := hexDigit(h); !ok {
						return -1
					}
				}
				i += 6
			default:
				return -1
			}
		default:
			return -1
		}
	}
}

const (
	ones   = 0x0101010101010101
	highs  = 0x8080808080808080
	slashs = '\\' * ones

	swapQuoteAndSpace = ('"' ^ ' ') * ones
	afterSwappedQuote = (' ' + 1) * ones
)

func plainEnd(data []byte, i int) int {
	for ; i+32 <= len(data); i += 32 {
		w := data[i : i+32 : i+32]
		t0 := special(binary.LittleEndian.Uint64(w[0:8]))
		if t0 != 0 {
			return i + bits.TrailingZeros64(t0)/8
		}
		t1 := special(binary.LittleEndian.Uint64(w[8:16]))
		t2 := special(binary.LittleEndian.Uint64(w[16:24]))
		t3 := special(binary.LittleEndian.Uint64(w[24:32]))
		if t1|t2|t3 == 0 {
			continue
		}
		switch {
		case t1 != 0:
			return i + 8 + bits.TrailingZeros64(t1)/8
		case t2 != 0:
			return i + 16 + bits.TrailingZeros64(t2)/8
		}
		return i + 24 + bits.TrailingZeros64(t3)/8
	}
	for ; i+8 <= len(data); i += 8 {
		if t := special(binary.LittleEndian.Uint64(data[i:])); t != 0 {
			return i + bits.TrailingZeros64(t)/8
		}
	}
	for i < len(data) && plain[data[i]] {
		i++
	}
	return i
}

func special(x uint64) uint64 {
	return (((x ^ swapQuoteAndSpace) - afterSwappedQuote) | ((x ^ slashs) - ones)) &^ x & highs
}

func hex4(s []byte) (rune, bool) {
	if len(s) < 6 || s[0] != '\\' || s[1] != 'u' {
		return 0, false
	}
	r := rune(0)
	for _, h := range s[2:6] {
		d, ok := hexDigit(h)
		if !ok {
			return 0, false
		}
		r = r<<4 | d
	}
	return r, true
}

func hexDigit(c byte) (rune, bool) {
	switch {
	case '0' <= c && c <= '9':
		return rune(c - '0'), true
	case 'a' <= c && c <= 'f':
		return rune(c - 'a' + 10), true
	case 'A' <= c && c <= 'F':
		return rune(c - 'A' + 10), true
	}
	return 0, false
}
