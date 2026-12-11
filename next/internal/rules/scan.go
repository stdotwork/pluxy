package rules

import (
	"bytes"
	"time"
)

func (r *Rule) scan(in []byte, isJSON bool, deadline time.Time, now func() time.Time, stopAtMatch bool) (out []byte, matches int, done, refused bool) {
	repl := r.replace
	if isJSON {
		repl = r.jsonRepl
	}
	var buf []byte
	var tr tracker
	last := 0
	for pos := 0; pos < len(in); {
		if !now().Before(deadline) {
			if buf == nil {
				return in, 0, false, false
			}
			return append(buf, in[last:]...), matches, false, false
		}
		end := min(len(in), pos+piece)
		off := pos
		for n := 1; off < end; n++ {
			if n%checkEvery == 0 && !now().Before(deadline) {
				if buf == nil {
					return in, 0, false, false
				}
				return append(buf, in[last:]...), matches, false, false
			}
			i := bytes.Index(in[off:min(len(in), end+len(r.literal)-1)], r.literal)
			if i < 0 {
				off = end
				break
			}
			s := off + i
			if !r.matchesAt(in, s, isJSON, &tr) {
				off = s + 1
				continue
			}
			e := s + r.matchEnd(in, s)
			if stopAtMatch {
				return in, matches + 1, true, true
			}
			if len(buf)+(s-last)+len(repl)+(len(in)-e) > max(MaxEditedBody, len(in)) {
				if buf == nil {
					return in, matches, false, false
				}
				return append(buf, in[last:]...), matches, false, false
			}
			matches++
			if buf == nil {
				buf = make([]byte, 0, len(in)+len(repl))
			}
			buf = append(buf, in[last:s]...)
			buf = append(buf, repl...)
			last, off = e, e
		}
		pos = max(end, off)
	}
	if buf == nil {
		return in, matches, true, false
	}
	return append(buf, in[last:]...), matches, true, false
}

func (r *Rule) matchEnd(in []byte, s int) int {
	return r.anchored.FindIndex(in[s:min(len(in), s+r.maxLen+1)])[1]
}

func looksJSON(b []byte) bool {
	for _, c := range b {
		switch c {
		case ' ', '\t', '\n', '\r':
			continue
		case '{', '[':
			return true
		}
		return false
	}
	return false
}

func isWord(c byte) bool {
	return c == '_' || (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func wordBefore(in []byte, s int, isJSON bool) bool {
	if s == 0 {
		return false
	}
	if isJSON {
		if s >= 2 && escaped(in, s-1) {
			return false
		}
		if s >= 6 && in[s-5] == 'u' && escaped(in, s-5) {
			c, ok := hex4(in[s-4 : s])
			return ok && c < 0x80 && isWord(byte(c))
		}
	}
	return isWord(in[s-1])
}

func escaped(in []byte, i int) bool {
	n := 0
	for j := i - 1; j >= 0 && in[j] == '\\'; j-- {
		n++
	}
	return n%2 == 1
}

func splitsEscape(in []byte, i int) bool {
	if i >= len(in) || i == 0 {
		return false
	}
	if escaped(in, i) {
		return true
	}
	for k := max(0, i-4); k < i; k++ {
		if in[k] == 'u' && escaped(in, k) {
			return true
		}
	}
	return false
}

func hex4(b []byte) (rune, bool) {
	var v rune
	for _, c := range b {
		switch {
		case c >= '0' && c <= '9':
			v = v<<4 | rune(c-'0')
		case c >= 'a' && c <= 'f':
			v = v<<4 | rune(c-'a'+10)
		case c >= 'A' && c <= 'F':
			v = v<<4 | rune(c-'A'+10)
		default:
			return 0, false
		}
	}
	return v, true
}

type tracker struct {
	pos    int
	inStr  bool
	strEnd int
}

func (t *tracker) advance(in []byte, to int) {
	for t.pos < to {
		if !t.inStr {
			i := bytes.IndexByte(in[t.pos:to], '"')
			if i < 0 {
				t.pos = to
				return
			}
			t.pos += i + 1
			t.inStr, t.strEnd = true, closingQuote(in, t.pos)
			continue
		}
		if t.strEnd < 0 || to <= t.strEnd {
			t.pos = to
			return
		}
		t.inStr, t.pos = false, t.strEnd+1
	}
}

func closingQuote(in []byte, from int) int {
	for p := from; p < len(in); {
		i := bytes.IndexByte(in[p:], '"')
		if i < 0 {
			return -1
		}
		if q := p + i; !escaped(in, q) {
			return q
		}
		p += i + 1
	}
	return -1
}

func (t *tracker) inString(in []byte, s int) bool {
	t.advance(in, s)
	return t.inStr && t.pos == s && t.strEnd >= 0 && !splitsEscape(in, s)
}

func (t *tracker) endsInValue(in []byte, e int) bool {
	if e > t.strEnd || splitsEscape(in, e) {
		return false
	}
	for _, c := range in[t.strEnd+1:] {
		switch c {
		case ' ', '\t', '\n', '\r':
			continue
		case ':':
			return false
		}
		return true
	}
	return true
}

const outsideJSONStrings = "0123456789+-.eEtrufalsn{}[]:, \t\r\n"

func (r *Rule) matchesAt(in []byte, s int, isJSON bool, tr *tracker) bool {
	if r.wordStart && wordBefore(in, s, isJSON) {
		return false
	}
	asText := !isJSON
	if isJSON && !tr.inString(in, s) {
		if r.strayable || (tr.inStr && tr.strEnd >= 0) {
			return false
		}
		asText = true
	}
	m := r.anchored.FindIndex(in[s:min(len(in), s+r.maxLen+1)])
	return m != nil && m[1] > 0 && (asText || tr.endsInValue(in, s+m[1]))
}

const gateFrom = 4

const checkEvery = 32

type finder struct {
	lits   [][]byte
	gate   *[1024]uint64
	byPair map[uint16][]int
}

func newFinder(rules []*Rule) *finder {
	f := &finder{}
	for _, r := range rules {
		f.lits = append(f.lits, r.literal)
	}
	if len(rules) < gateFrom {
		return f
	}
	f.gate, f.byPair = new([1024]uint64), map[uint16][]int{}
	for i, l := range f.lits {
		k := uint16(l[0])<<8 | uint16(l[1])
		f.gate[k>>6] |= 1 << (k & 63)
		f.byPair[k] = append(f.byPair[k], i)
	}
	return f
}

func (f *finder) find(in []byte, off, end int, next, hits []int) (int, []int) {
	if f.gate == nil {
		return f.findEach(in, off, end, next, hits)
	}
	stop := min(end+1, len(in))
	if off+1 >= stop {
		return -1, hits
	}
	g := f.gate
	window := in[off+1 : stop]
	prev := uint16(in[off])
	for j, c := range window {
		k := prev<<8 | uint16(c)
		prev = uint16(c)
		if g[k>>6]&(1<<(k&63)) == 0 {
			continue
		}
		i := off + j
		for _, r := range f.byPair[k] {
			if bytes.HasPrefix(in[i:], f.lits[r]) {
				hits = append(hits, r)
			}
		}
		if len(hits) > 0 {
			return i, hits
		}
	}
	return -1, hits
}

func (f *finder) findEach(in []byte, off, end int, next, hits []int) (int, []int) {
	best := -1
	for r, l := range f.lits {
		if next[r] < off && next[r] != len(in) {
			i := bytes.Index(in[off:], l)
			next[r] = len(in)
			if i >= 0 {
				next[r] = off + i
			}
		}
		if p := next[r]; p < end && (best < 0 || p < best) {
			best = p
		}
	}
	if best < 0 {
		return -1, hits
	}
	for r := range f.lits {
		if next[r] == best {
			hits = append(hits, r)
		}
	}
	return best, hits
}

func (s *Set) anyMatch(in []byte, isJSON bool, deadline time.Time) (found, done bool) {
	f := s.finder
	if f == nil {
		return false, true
	}
	var next []int
	if f.gate == nil {
		next = make([]int, len(f.lits))
		for i := range next {
			next[i] = -1
		}
	}
	var tr tracker
	var hits [8]int
	for pos := 0; pos < len(in); pos += piece {
		if !s.now().Before(deadline) {
			return false, false
		}
		end := min(len(in), pos+piece)
		for n, off := 1, pos; off < end; n++ {
			if n%checkEvery == 0 && !s.now().Before(deadline) {
				return false, false
			}
			p, rs := f.find(in, off, end, next, hits[:0])
			if p < 0 {
				break
			}
			for _, k := range rs {
				if s.request[k].matchesAt(in, p, isJSON, &tr) {
					return true, true
				}
			}
			off = p + 1
		}
	}
	return false, true
}
