package protocol

import (
	"bytes"
	"cmp"
	"encoding/base64"
	"encoding/json"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
	"unsafe"

	"github.com/stdotwork/pluxy/next/llm"
)

const Redacted = "[redacted]"

// Redactor removes one call's credential from what the call sends back. A nil Redactor changes
// nothing.
type Redactor struct {
	words   bool
	find    *strings.Replacer
	forms   []string
	byFirst [256][]string
	min     int
	chars   [256]bool
	spells  [256]bool
	numeric bool
	fffd    bool
}

// NewRedactor returns the Redactor for the credentials cs. Every string in a credential except its
// kind counts as secret.
func NewRedactor(cs ...*Credential) *Redactor {
	var secrets []string
	for _, c := range cs {
		if c == nil {
			continue
		}
		b, _ := json.Marshal(c)
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		delete(m, "kind")
		secrets = collectStrings(m, secrets)
		for _, s := range []string{c.APIKey, c.AccessToken, c.RefreshToken} {
			if !utf8.ValidString(s) {
				secrets = append(secrets, s)
			}
		}
		secrets = append(secrets, invalidStrings(c.Data, secrets)...)
	}
	for _, s := range secrets {
		if t := strings.TrimSpace(s); t != s && len(t) >= minFragment {
			secrets = append(secrets, t)
		}
		if strings.Contains(s, "\n") {
			for _, line := range strings.Split(s, "\n") {
				if line = strings.TrimSpace(line); len(line) >= minFragment {
					secrets = append(secrets, line)
				}
			}
		}
	}
	for _, s := range secrets {
		secrets = append(secrets, SecretParts(s, minFragment)...)
	}
	var variants []string
	for _, s := range secrets {
		variants = append(variants, encodings(s)...)
	}
	if len(variants) == 0 {
		return &Redactor{}
	}
	slices.SortFunc(variants, func(a, b string) int { return cmp.Compare(len(b), len(a)) })
	variants = slices.Compact(variants)
	red := &Redactor{forms: variants, min: len(variants[len(variants)-1])}
	gone := make([]string, 0, 2*len(variants))
	for _, v := range variants {
		red.byFirst[v[0]] = append(red.byFirst[v[0]], v)
		gone = append(gone, v, "")
		numeric := true
		for i := range len(v) {
			red.chars[v[i]] = true
			numeric = numeric && strings.IndexByte(numberChars, v[i]) >= 0
		}
		red.numeric = red.numeric || numeric
		red.fffd = red.fffd || strings.ContainsRune(v, utf8.RuneError)
		red.words = red.words || wordForm(v)
	}
	red.words = red.words && !red.fffd
	for c := range 256 {
		red.spells[c] = red.chars[c] || strings.IndexByte(escapeSyntax, byte(c)) >= 0 || !utf8.RuneStart(byte(c))
	}
	red.find = strings.NewReplacer(gone...)
	return red
}

// SecretParts returns the parts of the secret s that are secret on their own, each at least min
// bytes long, in the order found; none when s has none of the structures below. These structures
// are split, and each part split again, up to 4 times; of what is still left to split then, the
// last word and the parts nothing splits further are parts too:
//
//   - an authorization value, "Bearer <token>" or "Basic <base64>" (the scheme in any letter case):
//     the token, or the base64 text (standard or URL-safe, padded or not), what it decodes to when
//     that is text or holds a ":" ("user:password", in any encoding) and the password, or
//     the user name when the password is empty;
//   - a token behind a public prefix, "<prefix>$<token>" or "<prefix>:<token>" (such as Devin's
//     "devin-session-token$<jwt>", Meta's "dca:<token>" or a header line "Name: value"), where
//     the prefix is a letter and up to 31 more letters, digits, "-", "_" or ".", and the token
//     (spaces and tabs after the "$" or ":" aside) does not start with "/": the token;
//   - a cookie list, "name=value; name=value" (or one pair): each value, its double quotes
//     aside, where the name is an HTTP token and the value holds only cookie characters. A value
//     that is empty or only "=" characters, its quotes aside, adds no part.
//
// A prefix, a scheme or a cookie name is never a part.
func SecretParts(s string, min int) []string {
	var out []string
	seen := map[string]bool{s: true}
	add := func(p string) bool {
		if len(p) < min || len(p) == 0 || seen[p] {
			return false
		}
		seen[p] = true
		out = append(out, p)
		return true
	}
	var split func(string, int)
	split = func(s string, depth int) {
		shape := directParts(s)
		if depth == maxPartDepth {
			if len(shape.parts) > 0 {
				add(lastWord(s))
				for _, p := range shape.leafParts() {
					add(p)
				}
			}
			return
		}
		for _, p := range shape.parts {
			if add(p.text) {
				split(p.text, depth+1)
			}
		}
	}
	split(s, 0)
	return out
}

const maxPartDepth = 4

const maxPrefix = 32

type partKind int

const (
	partWrapped partKind = iota
	partValue
	partForm
)

type secretPart struct {
	text string
	kind partKind
}

type secretShape struct {
	parts []secretPart
	pair  string
	mixed bool
}

func directParts(s string) secretShape {
	s = strings.TrimSpace(s)
	var shape secretShape
	wrapped := false
	if i := strings.IndexAny(s, " \t"); i > 0 {
		scheme, rest := s[:i], strings.TrimLeft(s[i:], " \t")
		switch {
		case rest == "":
		case strings.EqualFold(scheme, "Bearer"):
			wrapped = true
			shape.parts = append(shape.parts, secretPart{rest, partWrapped})
		case strings.EqualFold(scheme, "Basic"):
			wrapped = true
			shape.parts = append(append(shape.parts, secretPart{rest, partWrapped}), basicParts(rest)...)
		}
	}
	if i, ok := publicPrefixEnd(s); ok {
		if rest := strings.TrimLeft(s[i+1:], " \t"); rest != "" && !strings.HasPrefix(rest, "/") {
			wrapped = true
			shape.parts = append(shape.parts, secretPart{rest, partWrapped})
		}
	}
	if strings.IndexByte(s, '=') >= 0 {
		pairs, other, pair := 0, false, ""
		for _, c := range strings.Split(s, ";") {
			if value, ok := cookiePair(c); ok {
				pairs++
				pair = strings.TrimSpace(c)
				shape.parts = append(shape.parts, secretPart{value, partValue})
			} else if strings.TrimSpace(c) != "" {
				other = true
			}
		}
		if !wrapped && pairs == 1 && !other {
			shape.pair = pair
		}
		shape.mixed = !wrapped && pairs > 0 && other
	}
	return shape
}

func basicParts(text string) []secretPart {
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		b, err := enc.DecodeString(text)
		if err != nil {
			continue
		}
		decoded := string(b)
		user, pass, ok := strings.Cut(decoded, ":")
		if !ok && !utf8.Valid(b) {
			continue
		}
		switch {
		case !ok:
			return []secretPart{{decoded, partWrapped}}
		case pass == "":
			return []secretPart{{decoded, partForm}, {user, partValue}}
		}
		return []secretPart{{decoded, partForm}, {pass, partValue}}
	}
	return nil
}

func (shape secretShape) leafParts() []string {
	var out []string
	for _, p := range shape.parts {
		if p.kind != partForm && len(directParts(p.text).parts) == 0 {
			out = append(out, p.text)
		}
	}
	return out
}

func lastWord(s string) string {
	s = strings.TrimSpace(s)
	return s[strings.LastIndexAny(strings.TrimRight(s, "="), " \t:$=")+1:]
}

func cookiePair(c string) (value string, ok bool) {
	name, value, ok := strings.Cut(strings.TrimSpace(c), "=")
	if len(value) >= 2 && value[0] == '"' && value[len(value)-1] == '"' {
		value = value[1 : len(value)-1]
	}
	if ok && name != "" && strings.Trim(value, "=") != "" && strings.IndexFunc(name, func(r rune) bool { return !tokenChar(r) }) < 0 &&
		strings.IndexFunc(value, func(r rune) bool { return !cookieChar(r) }) < 0 {
		return value, true
	}
	return "", false
}

func publicPrefixEnd(s string) (int, bool) {
	i := strings.IndexAny(s, "$:")
	return i, i > 0 && i <= maxPrefix && publicPrefix(s[:i])
}

func publicPrefix(p string) bool {
	for i, r := range p {
		letter := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z'
		if !letter && (i == 0 || !(r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.')) {
			return false
		}
	}
	return p != ""
}

// tokenChar reports whether r may be part of an HTTP token (RFC 9110 section 5.6.2).
func tokenChar(r rune) bool {
	return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("!#$%&'*+-.^_`|~", r)
}

// cookieChar reports whether r may be part of a cookie's value (RFC 6265 section 4.1.1).
func cookieChar(r rune) bool {
	return r > ' ' && r < 0x7f && r != '"' && r != ',' && r != ';' && r != '\\'
}

const minCutFragment = 4

// TrimCut returns head and tail, the start and the end of a body with the middle cut out, without
// the bytes beside the cut that could be the two parts of a secret cut in two: a run at the end of
// head that is the start of a form of the credential, and a run at the start of tail that is the
// end of one, each of at least 4 bytes.
func (r *Redactor) TrimCut(head, tail string) (string, string) {
	if r == nil || len(r.forms) == 0 {
		return head, tail
	}
	h, t := 0, 0
	for _, f := range r.forms {
		for k := min(len(f)-1, len(head)); k >= max(minCutFragment, h+1); k-- {
			if strings.HasSuffix(head, f[:k]) {
				h = k
				break
			}
		}
		for k := min(len(f)-1, len(tail)); k >= max(minCutFragment, t+1); k-- {
			if strings.HasPrefix(tail, f[len(f)-k:]) {
				t = k
				break
			}
		}
	}
	return head[:len(head)-h], tail[t:]
}

const numberChars = "+-.eE0123456789"

func collectStrings(v any, out []string) []string {
	switch v := v.(type) {
	case string:
		if v != "" {
			out = append(out, v)
		}
	case map[string]any:
		for _, x := range v {
			out = collectStrings(x, out)
		}
	case []any:
		for _, x := range v {
			out = collectStrings(x, out)
		}
	}
	return out
}

func invalidStrings(data []byte, secrets []string) []string {
	if utf8.Valid(data) {
		return nil
	}
	var out []string
	for i := 0; i < len(data); i++ {
		if data[i] != '"' {
			continue
		}
		end := i + 1
		for end < len(data) && data[end] != '"' {
			if data[end] == '\\' {
				end++
			}
			end++
		}
		content := view(data[i+1 : min(end, len(data))])
		if raw, _, _ := unescapeLayer(content, nil, false, jsonEscapes); !utf8.ValidString(raw) {
			if fixed, _, _ := unescapeLayer(content, nil, false, jsonEscapes|fixUTF8); slices.Contains(secrets, fixed) {
				out = append(out, raw)
			}
		}
		i = end
	}
	return out
}

const minFragment = 8

func encodings(s string) []string {
	q := strconv.Quote(s)
	out := []string{s, q[1 : len(q)-1], url.QueryEscape(s), url.PathEscape(s)}
	if j, err := json.Marshal(s); err == nil {
		inner := string(j[1 : len(j)-1])
		out = append(out, inner, strings.ReplaceAll(inner, "/", `\/`))
	}
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.URLEncoding} {
		out = append(out, enc.EncodeToString([]byte(s)), enc.WithPadding(base64.NoPadding).EncodeToString([]byte(s)))
		for off := range 3 {
			full := enc.WithPadding(base64.NoPadding).EncodeToString(append(make([]byte, off), s...))
			skip := (off*8 + 5) / 6
			end := (off + len(s)) / 3 * 4
			if end-skip >= minFragment {
				out = append(out, full[skip:end])
			}
		}
	}
	return out
}

// String returns s with the credential removed, also where s holds it only once its escapes are
// decoded.
func (r *Redactor) String(s string) string {
	if r == nil || len(r.forms) == 0 {
		return s
	}
	return r.text(s, 0, around{})
}

const maxDepth = 8

func (r *Redactor) text(s string, depth int, c around) string {
	if c.forced == nil && (len(s) < r.min || !r.mayHold(s)) {
		return s
	}
	if depth < maxDepth && c.forced == nil {
		if t := strings.TrimSpace(s); t != "" && strings.IndexByte(`{["`, t[0]) >= 0 && json.Valid([]byte(t)) {
			return string(r.redactJSON([]byte(s), depth+1, c.json()))
		}
	}
	if r.words && !c.pieces && r.liveEscape(s) {
		c.spelled = &spelling{r: r, s: s}
	}
	out := r.replaceForms(s, c)
	if !c.nested && r.liveEscape(out) {
		out = r.escaped(out)
	}
	return out
}

func (r *Redactor) replaceForms(s string, c around) string {
	if c.forced == nil && !r.holds(s) {
		return s
	}
	var b strings.Builder
	last := 0
	for i := 0; i < len(s); {
		if k, _ := slices.BinarySearchFunc(c.forced, i+1, func(sp span, t int) int { return cmp.Compare(sp.lo(), t) }); k > 0 && i < c.forced[k-1].hi() {
			b.WriteString(s[last:i])
			b.WriteString(Redacted)
			i, last = c.forced[k-1].hi(), c.forced[k-1].hi()
			continue
		}
		if end, cross, inside := r.secretNumber(s, i, c); inside || cross > end {
			from, to, zero := crossedTail(s, end, cross)
			if inside || to > from {
				b.WriteString(s[last:i])
				b.WriteByte('0')
				i, last = end, end
				if to > from {
					b.WriteString(s[end:from])
					if zero {
						b.WriteByte('0')
					} else {
						b.WriteString(Redacted)
					}
					i, last = to, to
				}
				continue
			}
		}
		n := r.formAt(s, i, c)
		if n == 0 {
			i++
			continue
		}
		b.WriteString(s[last:i])
		b.WriteString(Redacted)
		i += n
		last = i
	}
	if last == 0 {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
}

func (r *Redactor) secretNumber(s string, i int, c around) (end, cross int, inside bool) {
	if c := s[i]; !r.numeric || c != '-' && (c < '0' || c > '9') || i > 0 && strings.IndexByte(numberChars, s[i-1]) >= 0 {
		return 0, 0, false
	}
	start := strings.TrimRight(s[:i], " \t\r\n")
	if start == "" || strings.IndexByte(":[,", start[len(start)-1]) < 0 {
		return 0, 0, false
	}
	end = i
	for end < len(s) && strings.IndexByte(numberChars, s[end]) >= 0 {
		end++
	}
	if end < len(s) && strings.IndexByte(",]} \t\r\n", s[end]) < 0 {
		return 0, 0, false
	}
	cross = end
	for j := i; j < end; {
		n := r.formAt(s, j, c)
		if j+n > end {
			cross = j + n
			break
		}
		j += max(n, 1)
	}
	return end, cross, r.holds(s[i:end])
}

func crossedTail(s string, end, cross int) (from, to int, zero bool) {
	if cross <= end {
		return 0, 0, false
	}
	from = end + 1
	for from < cross && strings.IndexByte(" \t\r\n", s[from]) >= 0 {
		from++
	}
	if from >= cross || strings.ContainsAny(s[from:cross], `"{}[]:,`) {
		return 0, 0, false
	}
	if c := s[from]; s[end] == ',' && (c == '-' || c >= '0' && c <= '9') {
		to = from
		for to < len(s) && strings.IndexByte(numberChars, s[to]) >= 0 {
			to++
		}
		if to >= cross && (to == len(s) || strings.IndexByte(",]} \t\r\n", s[to]) >= 0) {
			return from, to, true
		}
	}
	return from, cross, false
}

func (r *Redactor) formAt(s string, i int, c around) int {
	for _, f := range r.byFirst[s[i]] {
		if strings.HasPrefix(s[i:], f) && !r.inWord(s, i, i+len(f), c) {
			return len(f)
		}
	}
	return 0
}

type around struct {
	spans   []span
	spelled *spelling
	pieces  bool
	nested  bool
	forced  []span
	body    *BodyRedactor
	at      int
}

func (c around) json() around {
	if c.spans != nil {
		return around{pieces: c.pieces, nested: c.nested}
	}
	return around{pieces: c.pieces, nested: c.nested, body: c.body, at: c.at}
}

type spelling struct {
	r     *Redactor
	s     string
	cuts  []span
	found bool
}

func (p *spelling) holds(i int) bool {
	if !p.found {
		cuts, _ := p.r.escapeCuts(p.s, true, maxDecodings)
		slices.SortFunc(cuts, func(a, b span) int { return cmp.Compare(a.start, b.start) })
		for _, sp := range cuts {
			if n := len(p.cuts); n > 0 && sp.start <= p.cuts[n-1].end {
				p.cuts[n-1].end = max(p.cuts[n-1].end, sp.end)
			} else {
				p.cuts = append(p.cuts, sp)
			}
		}
		p.found = true
	}
	k, _ := slices.BinarySearchFunc(p.cuts, i+1, func(sp span, t int) int { return cmp.Compare(sp.lo(), t) })
	return k > 0 && i < p.cuts[k-1].hi()
}

func (r *Redactor) inWord(s string, start, end int, c around) bool {
	if !r.words || end-start >= minFragment {
		return false
	}
	if c.pieces {
		return c.body != nil && c.bodyWord(s, start, end)
	}
	if !r.settledWord(s, start, end, true, true) {
		return false
	}
	before := start > 0 && letter(s[start]) && c.plain(s, start) && c.word(s, start-1, -1) && !r.covered(s, start-1, c)
	return before || end < len(s) && letter(s[end-1]) && c.plain(s, end-1) && c.word(s, end, 1) && !r.covered(s, end, c)
}

func (c around) bodyWord(s string, start, end int) bool {
	lo := start
	if c.spans != nil {
		lo = c.spans[start].lo()
		for k := start; k < end; k++ {
			if c.spans[k].lo() != lo+k-start || c.spans[k].hi() != lo+k-start+1 {
				return false
			}
		}
	}
	return c.body.wordAt(c.at+lo, s[start:end])
}

const wordReach = 64

func wordForm(f string) bool {
	return len(f) < minFragment && (letter(f[0]) || letter(f[len(f)-1]))
}

func plainWord(f string) bool {
	for i := range len(f) {
		if !letter(f[i]) {
			return false
		}
	}
	return len(f) < minFragment && strings.Trim(f, "eE") != ""
}

func (r *Redactor) inRun(c byte) bool { return letter(c) || r.spells[c] || c >= utf8.RuneSelf }

func (r *Redactor) settledWord(s string, i, j int, start, end bool) bool {
	if !r.words || !wordForm(s[i:j]) || !(i > 0 && letter(s[i]) && letter(s[i-1])) && !(j < len(s) && letter(s[j-1]) && letter(s[j])) {
		return false
	}
	a := i
	for a > 0 && r.inRun(s[a-1]) {
		if i-a == wordReach {
			return false
		}
		a--
	}
	if a < 2 && !start || a >= 2 && s[a-2] == '\\' {
		return false
	}
	e := j
	for e < len(s) && r.inRun(s[e]) {
		if e-j == wordReach {
			return false
		}
		e++
	}
	if e == len(s) && !end || strings.ContainsAny(s[a:e], `\%`) || !utf8.ValidString(s[a:e]) {
		return false
	}
	others, coverBefore, coverAfter := false, false, false
	for p := a; p < e; p++ {
		for _, f := range r.byFirst[s[p]] {
			if p == i && len(f) == j-i || !strings.HasPrefix(s[p:], f) {
				continue
			}
			if p < j && p+len(f) > i || !plainWord(f) {
				return false
			}
			others = true
			coverBefore = coverBefore || p+len(f) == i
			coverAfter = coverAfter || p == j
		}
	}
	if others && (r.chars['['] || r.chars[']']) {
		return false
	}
	before := i > 0 && letter(s[i]) && letter(s[i-1]) && !coverBefore
	after := j < len(s) && letter(s[j-1]) && letter(s[j]) && !coverAfter
	if !before && !after {
		return false
	}
	wl, wr := i, j
	for wl > a && letter(s[wl-1]) {
		wl--
	}
	for wr < e && letter(s[wr]) {
		wr++
	}
	if strings.Trim(s[wl:wr], numberChars) == "" {
		return false
	}
	num := func(c byte) bool { return strings.IndexByte(numberChars, c) >= 0 }
	if num(s[i]) {
		k := i
		for k > a && num(s[k-1]) {
			k--
		}
		if k == a && a > 0 && num(s[a-1]) {
			return false
		}
	}
	if num(s[j-1]) {
		k := j
		for k < e && num(s[k]) {
			k++
		}
		if k == e && e < len(s) && num(s[e]) {
			return false
		}
	}
	return true
}

func (c around) word(s string, i, step int) bool {
	if !letter(s[i]) {
		return false
	}
	for ; i >= 0 && i < len(s) && letter(s[i]); i += step {
		if !c.plain(s, i) {
			return false
		}
	}
	if i < 0 || i >= len(s) {
		return true
	}
	if step < 0 {
		return !escapeEnd(s[max(0, i-5):i+1]) && (c.decoded(i) || s[i] != '%')
	}
	return s[i] != '\\' && s[i] != '%'
}

func (c around) plain(s string, i int) bool {
	return c.decoded(i) && !escapeEnd(s[max(0, i-5):i+1])
}

func (c around) decoded(i int) bool {
	return c.spans == nil || c.spans[i].hi()-c.spans[i].lo() == 1
}

func (r *Redactor) covered(s string, p int, c around) bool {
	if c.spelled != nil && c.spelled.holds(p) {
		return true
	}
	for _, f := range r.forms {
		if strings.Contains(s[max(0, p-len(f)+1):min(len(s), p+len(f))], f) {
			return true
		}
	}
	return false
}

func escapeEnd(l string) bool {
	n := len(l)
	return n >= 2 && l[n-2] == '\\' ||
		n >= 3 && l[n-3] == '%' && isHex(l[n-2]) && isHex(l[n-1]) ||
		n >= 6 && l[n-6] == '\\' && l[n-5] == 'u' && allHex(l[n-4:])
}

func letter(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }

func (r *Redactor) mayHold(s string) bool {
	return r.holds(s) || r.liveEscape(s) || r.fffd && !utf8.ValidString(s)
}

func (r *Redactor) holds(s string) bool {
	var n counter
	_, _ = r.find.WriteString(&n, s)
	return int(n) < len(s)
}

type counter int

func (c *counter) Write(p []byte) (int, error)       { *c += counter(len(p)); return len(p), nil }
func (c *counter) WriteString(s string) (int, error) { *c += counter(len(s)); return len(s), nil }

func (r *Redactor) liveEscape(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' && s[i] != '%' {
			continue
		}
		v, n := escapeAt(s, i, allEscapes)
		if n == 0 {
			continue
		}
		var buf [utf8.UTFMax]byte
		d := buf[:1]
		if buf[0] = byte(v); s[i] == '\\' {
			d = buf[:utf8.EncodeRune(buf[:], v)]
		}
		for _, c := range d {
			if r.chars[c] || strings.IndexByte(`\%0123456789abcdefABCDEF`, c) >= 0 || s[i] == '%' && strings.IndexByte(`ubfnrt"/`, c) >= 0 {
				return true
			}
		}
		i += n - 1
	}
	return false
}

const (
	jsonEscapes = 1 << iota
	percentEscapes
	fixUTF8
	allEscapes = jsonEscapes | percentEscapes
)

// As encoding/json does, an unpaired surrogate decodes to U+FFFD.
func escapeAt(s string, i int, kinds int) (v rune, n int) {
	if s[i] == '%' && kinds&percentEscapes != 0 {
		if i+2 < len(s) && isHex(s[i+1]) && isHex(s[i+2]) {
			return rune(unhex(s[i+1])<<4 | unhex(s[i+2])), 3
		}
		return 0, 0
	}
	if s[i] != '\\' || kinds&jsonEscapes == 0 || i+1 >= len(s) {
		return 0, 0
	}
	switch c := s[i+1]; c {
	case '"', '\\', '/':
		return rune(c), 2
	case 'b':
		return '\b', 2
	case 'f':
		return '\f', 2
	case 'n':
		return '\n', 2
	case 'r':
		return '\r', 2
	case 't':
		return '\t', 2
	case 'u':
		r1, ok := hex4(s, i+2)
		if !ok {
			return 0, 0
		}
		if !utf16.IsSurrogate(r1) {
			return r1, 6
		}
		if i+7 < len(s) && s[i+6] == '\\' && s[i+7] == 'u' {
			if r2, ok := hex4(s, i+8); ok {
				if d := utf16.DecodeRune(r1, r2); d != unicode.ReplacementChar {
					return d, 12
				}
			}
		}
		return unicode.ReplacementChar, 6
	}
	return 0, 0
}

func hex4(s string, i int) (rune, bool) {
	if i+4 > len(s) {
		return 0, false
	}
	var v rune
	for _, c := range []byte(s[i : i+4]) {
		if !isHex(c) {
			return 0, false
		}
		v = v<<4 | rune(unhex(c))
	}
	return v, true
}

func isHex(c byte) bool { return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F' }

func unhex(c byte) byte {
	switch {
	case c <= '9':
		return c - '0'
	case c <= 'F':
		return c - 'A' + 10
	}
	return c - 'a' + 10
}

type span struct{ start, end int32 }

func newSpan(start, end int) span { return span{int32(start), int32(end)} }

func (sp span) lo() int { return int(sp.start) }
func (sp span) hi() int { return int(sp.end) }

func endsAfter(spans []span, pos int) int {
	k, _ := slices.BinarySearchFunc(spans, pos, func(sp span, x int) int { return cmp.Compare(sp.hi(), x+1) })
	return k
}

func unescapeLayer(s string, from []span, track bool, kinds int) (string, []span, bool) {
	out := make([]byte, 0, len(s))
	var spans []span
	if track {
		spans = make([]span, 0, len(s))
	}
	changed := false
	for i := 0; i < len(s); {
		v, n := escapeAt(s, i, kinds)
		switch {
		case n == 0 && kinds&fixUTF8 != 0 && s[i] >= utf8.RuneSelf:
			var size int
			if v, size = utf8.DecodeRuneInString(s[i:]); v == utf8.RuneError && size == 1 {
				changed = true
			}
			n = size
			out = utf8.AppendRune(out, v)
		case n == 0:
			n = 1
			out = append(out, s[i])
		default:
			changed = true
			if s[i] == '%' {
				out = append(out, byte(v))
			} else {
				out = utf8.AppendRune(out, v)
			}
		}
		if track {
			sp := newSpan(i, i+n)
			if from != nil {
				sp = span{from[i].start, from[i+n-1].end}
			}
			for len(spans) < len(out) {
				spans = append(spans, sp)
			}
		}
		i += n
	}
	return string(out), spans, changed
}

func (r *Redactor) escaped(s string) string {
	cuts, all := r.spelledCuts(s, maxDecodings)
	if all {
		return Redacted
	}
	return string(cutOut([]byte(s), cuts))
}

func (r *Redactor) spelledCuts(s string, limit int) (cuts []span, all bool) {
	hit, over := r.decodingsUpTo(s, limit, false, func(d string, _ []span) bool { return r.holds(d) })
	if !hit && !over {
		return nil, false
	}
	cuts, over2 := r.escapeCuts(s, false, limit)
	return cuts, over || over2
}

func (r *Redactor) escapedContent(raw []byte) []byte {
	if !r.liveEscape(view(raw)) {
		return raw
	}
	quoted := append(append([]byte{'"'}, raw...), '"')
	s, fixed := view(quoted), []span(nil)
	if r.fffd && !utf8.Valid(quoted) {
		s, fixed, _ = unescapeLayer(s, nil, true, fixUTF8)
	}
	if len(s) < r.min || !r.liveEscape(s) {
		return raw
	}
	cuts, all := r.spelledCuts(s, rawDecodings)
	if all {
		return []byte(Redacted)
	}
	if len(cuts) == 0 {
		return raw
	}
	bounds := charBounds(raw, newSpan(0, len(raw)))
	inside := cuts[:0]
	for _, c := range cuts {
		if fixed != nil {
			c = span{fixed[c.lo()].start, fixed[c.hi()-1].end}
		}
		if lo, hi := max(c.lo(), 1)-1, min(c.hi(), len(raw)+1)-1; lo < hi {
			inside = append(inside, boundSpan(bounds, lo, hi))
		}
	}
	if len(inside) == 0 {
		return raw
	}
	return cutOut(raw, apartFrom(raw, inside, innerMarks(raw)))
}

type marks struct{ quotes, escapes []span }

func innerMarks(raw []byte) marks {
	var m marks
	if d, spans, changed := unescapeLayer(view(raw), nil, true, jsonEscapes); changed {
		m.add(d, spans, 1)
	}
	slices.SortFunc(m.quotes, func(a, b span) int { return cmp.Compare(a.start, b.start) })
	slices.SortFunc(m.escapes, func(a, b span) int { return cmp.Or(cmp.Compare(a.start, b.start), cmp.Compare(b.end, a.end)) })
	outer := m.escapes[:0]
	for _, u := range m.escapes {
		if n := len(outer); n == 0 || u.lo() >= outer[n-1].hi() {
			outer = append(outer, u)
		}
	}
	m.escapes = outer
	return m
}

func (m *marks) add(d string, spans []span, depth int) {
	if depth > maxDepth || !json.Valid([]byte(d)) {
		return
	}
	for i := 0; i < len(d); i++ {
		if d[i] != '"' {
			continue
		}
		end := i + 1
		for end < len(d) && d[end] != '"' {
			if d[end] == '\\' {
				n := 2
				if d[end+1] == 'u' {
					n = 6
				}
				m.escapes = append(m.escapes, span{spans[end].start, spans[end+n-1].end})
				end += n
				continue
			}
			end++
		}
		m.quotes = append(m.quotes, spans[i], spans[end])
		if content := d[i+1 : end]; strings.IndexByte(content, '\\') >= 0 {
			if inner, innerSpans, ok := unescapeLayer(content, spans[i+1:end], true, jsonEscapes); ok {
				m.add(inner, innerSpans, depth+1)
			}
		}
		i = end
	}
}

func apartFrom(raw []byte, cuts []span, m marks) []span {
	if len(m.quotes) == 0 {
		return cuts
	}
	quotes := m.quotes
	out := cuts[:0:0]
	for _, c := range cuts {
		c = widened(c, m.escapes)
		var pieces []span
		lo, split := c.lo(), false
		for k := endsAfter(quotes, c.lo()); k < len(quotes) && quotes[k].lo() < c.hi(); k++ {
			if q := quotes[k]; q.lo() > lo {
				pieces = append(pieces, newSpan(lo, q.lo()))
			}
			lo, split = max(lo, quotes[k].hi()), true
		}
		if !split {
			out = append(out, c)
			continue
		}
		if lo < c.hi() {
			pieces = append(pieces, newSpan(lo, c.hi()))
		}
		for _, p := range pieces {
			if bytes.ContainsAny(raw[p.lo():p.hi()], `\%`) {
				out = append(out, pieces...)
				break
			}
		}
	}
	return out
}

func widened(c span, units []span) span {
	if k := endsAfter(units, c.lo()); k < len(units) && units[k].lo() < c.lo() {
		c.start = units[k].start
	}
	if k := endsAfter(units, c.hi()-1); k < len(units) && units[k].lo() < c.hi() {
		c.end = max(c.end, units[k].end)
	}
	return c
}

func cutOut(b []byte, cuts []span) []byte {
	if len(cuts) == 0 {
		return b
	}
	slices.SortFunc(cuts, func(a, b span) int { return cmp.Compare(a.start, b.start) })
	var out []byte
	last := 0
	for i := 0; i < len(cuts); {
		c := cuts[i]
		for i++; i < len(cuts) && cuts[i].start < c.end; i++ {
			c.end = max(c.end, cuts[i].end)
		}
		out = append(append(out, b[last:c.lo()]...), Redacted...)
		last = c.hi()
	}
	return append(out, b[last:]...)
}

func (r *Redactor) escapeCuts(s string, spelledOnly bool, limit int) ([]span, bool) {
	var cuts []span
	_, over := r.decodingsUpTo(s, limit, true, func(d string, spans []span) bool {
		for _, f := range r.forms {
			for off := 0; ; {
				k := strings.Index(d[off:], f)
				if k < 0 {
					break
				}
				k += off
				c := span{spans[k].start, spans[k+len(f)-1].end}
				if c.hi()-c.lo() > len(f) || !spelledOnly && len(f) >= minFragment {
					cuts = append(cuts, c)
				}
				off = k + 1
			}
		}
		return false
	})
	return cuts, over
}

const maxDecodings = 16

const rawDecodings = 3 * maxDecodings

func (r *Redactor) decodings(s string, track bool, visit func(string, []span) bool) (found, over bool) {
	return r.decodingsUpTo(s, maxDecodings, track, visit)
}

func (r *Redactor) decodingsUpTo(s string, limit int, track bool, visit func(string, []span) bool) (found, over bool) {
	type layer struct {
		s    string
		from []span
	}
	seen := map[string]bool{s: true}
	frontier := []layer{{s, nil}}
	for depth := 0; depth < maxDepth && len(frontier) > 0; depth++ {
		var next []layer
		for _, l := range frontier {
			if !r.liveEscape(l.s) {
				continue
			}
			for _, kinds := range []int{allEscapes, jsonEscapes, percentEscapes} {
				d, spans, changed := unescapeLayer(l.s, l.from, track, kinds)
				if !changed || seen[d] {
					continue
				}
				if seen[d] = true; len(seen) > limit {
					return false, true
				}
				if visit(d, spans) {
					return true, false
				}
				next = append(next, layer{d, spans})
			}
		}
		frontier = next
	}
	return false, false
}

func (r *Redactor) raw(b json.RawMessage) json.RawMessage {
	if r == nil || len(r.forms) == 0 || len(b) < r.min && !r.fffd || !r.mayHold(view(b)) {
		return b
	}
	var out []byte
	if json.Valid(b) {
		out = r.redactJSON(b, 0, around{})
	} else {
		out = []byte(r.text(string(b), 0, around{}))
	}
	if bytes.Equal(out, b) {
		return b
	}
	return llm.RawJSON(out)
}

// Raw returns the JSON b with the credential removed from each of its strings, still valid JSON.
func (r *Redactor) Raw(b json.RawMessage) json.RawMessage { return r.raw(b) }

func view(b []byte) string { return unsafe.String(unsafe.SliceData(b), len(b)) }

func (r *Redactor) redactJSON(b []byte, depth int, c around) []byte {
	cuts := r.cutsAcrossQuotes(b, c)
	var out []byte
	last := 0
	for i := 0; i < len(b); i++ {
		if c := b[i]; c == '-' || c >= '0' && c <= '9' {
			end := i
			for end < len(b) && strings.IndexByte(numberChars, b[end]) >= 0 {
				end++
			}
			if tok := b[i:end]; r.numeric && len(tok) >= r.min && r.holds(view(tok)) {
				out = append(append(out, b[last:i]...), '0')
				last = end
			}
			i = end - 1
			continue
		}
		if b[i] != '"' {
			continue
		}
		end := i + 1
		for end < len(b) && b[end] != '"' {
			if b[end] == '\\' {
				end++
			}
			end++
		}
		content := b[i+1 : end]
		red := content
		forced := within(cuts, i+1, end)
		if forced != nil || (len(content) >= r.min || r.fffd) && r.mayHold(view(content)) {
			s, spans := string(content), []span(nil)
			if bytes.IndexByte(content, '\\') >= 0 || r.fffd && !utf8.Valid(content) {
				s, spans, _ = unescapeLayer(view(content), nil, true, jsonEscapes|fixUTF8)
			}
			cc := around{spans: spans, pieces: c.pieces, nested: true, forced: decodedSpans(forced, spans), body: c.body, at: c.at + i + 1}
			if t := r.text(s, depth, cc); t != s {
				red = keepBytes(content, s, spans, t)
			}
		}
		if !c.nested {
			red = r.escapedContent(red)
		}
		if !bytes.Equal(red, content) {
			out = append(append(append(append(out, b[last:i]...), '"'), red...), '"')
			last = end + 1
		}
		i = end
	}
	if out == nil {
		return b
	}
	return append(out, b[last:]...)
}

func within(cuts []span, lo, hi int) []span {
	var out []span
	for k := endsAfter(cuts, lo); k < len(cuts) && cuts[k].lo() < hi; k++ {
		out = append(out, newSpan(max(cuts[k].lo(), lo)-lo, min(cuts[k].hi(), hi)-lo))
	}
	return out
}

func decodedSpans(raw []span, spans []span) []span {
	if raw == nil || spans == nil {
		return raw
	}
	at := func(x int) int {
		k, _ := slices.BinarySearchFunc(spans, x, func(sp span, t int) int { return cmp.Compare(sp.lo(), t) })
		return k
	}
	out := make([]span, 0, len(raw))
	for _, c := range raw {
		out = append(out, newSpan(at(c.lo()), at(c.hi())))
	}
	return out
}

func (r *Redactor) cutsAcrossQuotes(b []byte, c around) []span {
	if !r.chars['"'] {
		return nil
	}
	var strs []span
	for i := 0; i < len(b); i++ {
		if b[i] != '"' {
			continue
		}
		end := i + 1
		for end < len(b) && b[end] != '"' {
			if b[end] == '\\' {
				end++
			}
			end++
		}
		strs = append(strs, newSpan(i+1, min(end, len(b))))
		i = end
	}
	var cuts []span
	for _, f := range r.forms {
		if strings.IndexByte(f, '"') < 0 {
			continue
		}
		for off := 0; ; off++ {
			k := bytes.Index(b[off:], []byte(f))
			if k < 0 {
				break
			}
			off += k
			p, q := off, off+len(f)
			var touched []span
			for k := endsAfter(strs, p); k < len(strs) && strs[k].lo() < q; k++ {
				touched = append(touched, strs[k])
			}
			if len(touched) == 0 || len(touched) == 1 && touched[0].lo() <= p && q <= touched[0].hi() || r.inWord(view(b), p, q, c) {
				continue
			}
			for _, sp := range touched {
				cuts = append(cuts, charSpan(b, sp, max(p, sp.lo()), min(q, sp.hi())))
			}
		}
	}
	slices.SortFunc(cuts, func(a, b span) int { return cmp.Compare(a.start, b.start) })
	merged := cuts[:0]
	for _, c := range cuts {
		if n := len(merged); n > 0 && c.lo() <= merged[n-1].hi() {
			merged[n-1].end = max(merged[n-1].end, c.end)
		} else {
			merged = append(merged, c)
		}
	}
	return merged
}

func charSpan(b []byte, str span, from, to int) span {
	return boundSpan(charBounds(b, str), from, to)
}

func charBounds(b []byte, str span) []int {
	bounds := make([]int, 1, str.hi()-str.lo()+1)
	bounds[0] = str.lo()
	for i := str.lo(); i < str.hi(); {
		n := 1
		switch {
		case b[i] == '\\' && i+1 < str.hi() && b[i+1] == 'u':
			n = min(6, str.hi()-i)
		case b[i] == '\\':
			n = min(2, str.hi()-i)
		case b[i] >= utf8.RuneSelf:
			_, n = utf8.DecodeRune(b[i:str.hi()])
		}
		i += n
		bounds = append(bounds, i)
	}
	return bounds
}

func boundSpan(bounds []int, from, to int) span {
	starts, ends := bounds[:max(len(bounds)-1, 1)], bounds[1:]
	k, _ := slices.BinarySearch(starts, from+1)
	lo := starts[max(k, 1)-1]
	hi := bounds[0]
	if to > hi {
		if e, _ := slices.BinarySearch(ends, to); e < len(ends) {
			hi = ends[e]
		}
	}
	return newSpan(lo, max(hi, lo))
}

func keepBytes(raw []byte, s string, spans []span, red string) []byte {
	p := 0
	for p < len(s) && p < len(red) && s[p] == red[p] {
		p++
	}
	for p > 0 && (p < len(s) && !utf8.RuneStart(s[p]) || p < len(red) && !utf8.RuneStart(red[p])) {
		p--
	}
	q := 0
	for q < len(s)-p && q < len(red)-p && s[len(s)-1-q] == red[len(red)-1-q] {
		q++
	}
	for q > 0 && (!utf8.RuneStart(s[len(s)-q]) || !utf8.RuneStart(red[len(red)-q])) {
		q--
	}
	rawStart, rawEnd := p, len(raw)-q
	if spans != nil {
		rawStart, rawEnd = 0, len(raw)
		if p > 0 {
			rawStart = spans[p-1].hi()
		}
		if q > 0 {
			rawEnd = spans[len(s)-q].lo()
		}
	}
	mid := encodeString(red[p : len(red)-q])
	out := append([]byte(nil), raw[:rawStart]...)
	out = append(out, mid[1:len(mid)-1]...)
	return append(out, raw[rawEnd:]...)
}

func encodeString(s string) []byte {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s)
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n"))
}

var (
	codes = set(llm.CodeInvalidRequest, llm.CodeAuth, llm.CodePermission, llm.CodeAccountClosed, llm.CodeNotFound, llm.CodeRateLimit,
		llm.CodeQuota, llm.CodeUnsupported, llm.CodeUpstream, llm.CodeUnavailable, llm.CodeCancelled, llm.CodeInternal,
		llm.CodeExtensionCrashed, llm.CodeExtensionProtocol, llm.CodeExtensionUnavailable, llm.CodeExtensionTimeout)
	scopes   = set(llm.ScopeRequest, llm.ScopeCredential, llm.ScopeModel, llm.ScopeEndpoint)
	finishes = set(llm.FinishStop, llm.FinishLength, llm.FinishToolCalls, llm.FinishContentFilter, llm.FinishOther)
	formats  = set(llm.FormatOpenAIChat, llm.FormatOpenAIResponses, llm.FormatAnthropicMessages, llm.FormatGeminiGenerate,
		llm.FormatOpenAIResponsesCompact, llm.FormatCodexAlphaSearch, llm.FormatGeminiInteractions,
		llm.FormatOpenAIImagesGenerations, llm.FormatOpenAIImagesEdits, llm.OpaqueDevin)
	mediaKinds      = set(llm.MediaImage, llm.MediaAudio)
	reasoningFields = set(llm.ReasoningFieldReasoning, llm.ReasoningFieldReasoningContent)
	candidateKinds  = set(
		llm.CandidateTextDelta, llm.CandidateReasoningDelta,
		llm.CandidateToolCallStart, llm.CandidateToolInputDelta, llm.CandidateToolCallEnd,
		llm.CandidateMedia, llm.CandidateFinish,
	)
)

func set(values ...string) map[string]bool {
	m := map[string]bool{"": true}
	for _, v := range values {
		m[v] = true
	}
	return m
}

func (r *Redactor) field(s string, known map[string]bool) string {
	if known[s] || r.String(s) == s {
		return s
	}
	return Redacted
}

// Event returns ev with the credential removed from the text and upstream data it carries:
// error messages, codes and scopes, every raw field, reasoning's opaque data and its format, the
// translation report, the reply's format and finish reason, and the identifiers the upstream
// names the reply with (its id and model, tool call IDs and names, the raw finish reason).
// Generated content (deltas) is the reply itself and is left alone.
func (r *Redactor) Event(ev llm.Event) llm.Event {
	if r == nil || len(r.forms) == 0 {
		return ev
	}
	ev.Raw = r.raw(ev.Raw)
	if ev.Response != nil {
		resp := *ev.Response
		resp.ID = r.String(resp.ID)
		resp.Model = r.String(resp.Model)
		resp.Raw = r.raw(resp.Raw)
		resp.Format = r.field(resp.Format, formats)
		if t := resp.Translation; t != nil {
			tr := *t
			tr.From, tr.To = r.String(tr.From), r.String(tr.To)
			tr.Losses = slices.Clone(tr.Losses)
			for i, l := range tr.Losses {
				tr.Losses[i] = llm.Loss{Kind: r.String(l.Kind), Path: r.String(l.Path), Detail: r.String(l.Detail)}
			}
			resp.Translation = &tr
		}
		if len(resp.Headers) > 0 {
			h := make(map[string]string, len(resp.Headers))
			for k, v := range resp.Headers {
				h[r.String(k)] = r.String(v)
			}
			resp.Headers = h
		}
		ev.Response = &resp
	}
	if ev.Item != nil {
		it := *ev.Item
		it.CallID = r.String(it.CallID)
		it.Name = r.String(it.Name)
		it.ReasoningField = r.field(it.ReasoningField, reasoningFields)
		ev.Item = &it
	}
	if ev.Finish != nil {
		f := *ev.Finish
		f.Reason, f.RawReason = r.field(f.Reason, finishes), r.String(f.RawReason)
		ev.Finish = &f
	}
	ev.Usage = r.usage(ev.Usage)
	if ev.AccountQuota != nil {
		q := *ev.AccountQuota
		q.Plan, q.PlanTier, q.Raw = r.String(q.Plan), r.String(q.PlanTier), r.raw(q.Raw)
		q.Limits = slices.Clone(q.Limits)
		for i := range q.Limits {
			l := &q.Limits[i]
			l.ID, l.Label, l.Unit, l.Note = r.String(l.ID), r.String(l.Label), r.String(l.Unit), r.String(l.Note)
			l.Models = slices.Clone(l.Models)
			for j := range l.Models {
				l.Models[j] = r.String(l.Models[j])
			}
		}
		q.Resets = slices.Clone(q.Resets)
		for i := range q.Resets {
			x := &q.Resets[i]
			x.ID, x.Label, x.Reason = r.String(x.ID), r.String(x.Label), r.String(x.Reason)
			x.Clears = slices.Clone(x.Clears)
			for j := range x.Clears {
				x.Clears[j] = r.String(x.Clears[j])
			}
		}
		ev.AccountQuota = &q
	}
	if ev.Opaque != nil {
		o := *ev.Opaque
		o.Format, o.Data = r.field(o.Format, formats), r.String(o.Data)
		ev.Opaque = &o
	}
	if len(ev.Citations) > 0 {
		cits := slices.Clone(ev.Citations)
		for i := range cits {
			cits[i].URL = r.String(cits[i].URL)
			cits[i].Title = r.String(cits[i].Title)
		}
		ev.Citations = cits
	}
	if len(ev.Sources) > 0 {
		srcs := slices.Clone(ev.Sources)
		for i := range srcs {
			srcs[i].URL = r.String(srcs[i].URL)
			srcs[i].Title = r.String(srcs[i].Title)
		}
		ev.Sources = srcs
	}
	if len(ev.SearchQueries) > 0 {
		queries := slices.Clone(ev.SearchQueries)
		for i := range queries {
			queries[i] = r.String(queries[i])
		}
		ev.SearchQueries = queries
	}
	if len(ev.CodeExecutions) > 0 {
		runs := slices.Clone(ev.CodeExecutions)
		for i := range runs {
			runs[i].Code = r.String(runs[i].Code)
			runs[i].Language = r.String(runs[i].Language)
			runs[i].Output = r.String(runs[i].Output)
		}
		ev.CodeExecutions = runs
	}
	if ev.Media != nil {
		m := *ev.Media
		m.Kind = r.field(m.Kind, mediaKinds)
		m.MediaType = r.String(m.MediaType)
		m.Data = r.String(m.Data)
		ev.Media = &m
	}
	if ev.Candidate != nil {
		c := *ev.Candidate
		c.Kind = r.field(c.Kind, candidateKinds)
		c.Delta = r.String(c.Delta)
		c.CallID = r.String(c.CallID)
		c.Name = r.String(c.Name)
		if c.Media != nil {
			m := *c.Media
			m.Kind = r.field(m.Kind, mediaKinds)
			m.MediaType = r.String(m.MediaType)
			m.Data = r.String(m.Data)
			c.Media = &m
		}
		if c.Finish != nil {
			f := *c.Finish
			f.Reason = r.field(f.Reason, finishes)
			f.RawReason = r.String(f.RawReason)
			c.Finish = &f
		}
		ev.Candidate = &c
	}
	if ev.Error != nil {
		e := *ev.Error
		e.Code, e.Scope = r.field(e.Code, codes), r.field(e.Scope, scopes)
		e.Message = r.String(e.Message)
		e.ProviderCode = r.String(e.ProviderCode)
		if e.Dropped != nil {
			e.Dropped = slices.Clone(e.Dropped)
			for i, p := range e.Dropped {
				e.Dropped[i] = r.String(p)
			}
		}
		if len(e.Headers) > 0 {
			h := make(map[string]string, len(e.Headers))
			for k, v := range e.Headers {
				h[r.String(k)] = r.String(v)
			}
			e.Headers = h
		}
		e.Raw = r.raw(e.Raw)
		e.Usage = r.usage(e.Usage)
		ev.Error = &e
	}
	return ev
}

func (r *Redactor) Body() *BodyRedactor {
	return &BodyRedactor{r: r, words: r != nil && r.words}
}

type numState uint8

const (
	numNone numState = iota
	numReady
	numDigits
	numRedacted
)

// BodyRedactor removes the credential from a body that arrives in pieces, where a form of it may
// be cut between two pieces or more. Write takes each piece in turn and returns what may be sent
// on now; Flush returns the rest once the body ends (a body that breaks off can drop it instead).
type BodyRedactor struct {
	r       *Redactor
	held    string
	sent    int
	partial string
	cont    bool
	next    []string
	drop    bool
	stretch int
	num     numState
	numTail bool
	words   bool
	queue   []string
	queued  int
	seen    string
	seenAt  int
	fed     int
	root    string
	final   bool
}

const maxNumberHold = 64

const escapeBytes = 12

func (b *BodyRedactor) escapeHold() int { return max(escapeBytes*len(b.r.forms[0]), runHold) }

const runHold = 12 << (maxDepth - 2)

func (b *BodyRedactor) escapeWindow() int { return max(b.escapeHold(), 12*maxDepth) }

func (b *BodyRedactor) maxStretch() int { return 6*maxDepth + len(b.r.forms[0]) }

const escapeSyntax = `\%"/bfnrtu0123456789abcdefABCDEF`

func (b *BodyRedactor) spells(c byte) bool { return b.r.spells[c] }

const maxChunk = 16 << 10

// Write returns the redacted text of the body so far that more text cannot change.
func (b *BodyRedactor) Write(piece string) string {
	if b.r == nil || len(b.r.forms) == 0 {
		return piece
	}
	if b.r.fffd {
		piece = b.fixUTF8(piece, false)
	}
	if b.words {
		b.seen += piece
		b.queue = append(b.queue, piece)
		b.queued += len(piece)
		return b.drain()
	}
	return b.feed(piece)
}

func (b *BodyRedactor) feed(piece string) string {
	if len(piece) <= maxChunk {
		return b.write(piece)
	}
	var out strings.Builder
	out.Grow(len(piece))
	for len(piece) > 0 {
		n := min(len(piece), maxChunk)
		for k := n; n < len(piece) && k > n-utf8.UTFMax && k > 0; k-- {
			if utf8.RuneStart(piece[k]) {
				n = k
				break
			}
		}
		out.WriteString(b.write(piece[:n]))
		piece = piece[n:]
	}
	return out.String()
}

func (b *BodyRedactor) write(piece string) string {
	b.fed += len(piece)
	s := b.held + piece
	b.root = s
	if b.drop {
		return b.dropping(s, len(b.held), false)
	}
	if b.cont {
		return b.follow(s, false)
	}
	if b.num != numNone {
		return b.writeNum(s, len(b.held), false)
	}
	return b.emit(s, false)
}

func (b *BodyRedactor) drain() string {
	ready := b.seenAt + b.undecided(b.fed-b.seenAt)
	var out strings.Builder
	for len(b.queue) > 0 && (b.final || b.queued > maxChunk || b.fed+len(b.queue[0]) <= ready) {
		piece := b.queue[0]
		b.queue, b.queued = b.queue[1:], b.queued-len(piece)
		out.WriteString(b.feed(piece))
	}
	b.root = ""
	if keep := b.fed - len(b.held) - wordReach - 2 - b.seenAt; keep > 0 {
		b.seen, b.seenAt = strings.Clone(b.seen[keep:]), b.seenAt+keep
	}
	return out.String()
}

func (b *BodyRedactor) undecided(from int) int {
	s := b.seen
	q := len(s)
	for q > 0 && len(s)-q < wordReach && b.r.inRun(s[q-1]) {
		q--
	}
	for p := max(from, q-minFragment); p < len(s); p++ {
		for _, f := range b.r.byFirst[s[p]] {
			if !wordForm(f) {
				continue
			}
			if len(f) > len(s)-p {
				if strings.HasPrefix(f, s[p:]) {
					return p
				}
			} else if strings.HasPrefix(s[p:], f) && !b.r.runEnds(s, p+len(f)) {
				return p
			}
		}
	}
	return len(s)
}

func (r *Redactor) runEnds(s string, j int) bool {
	for e := j; e < len(s); e++ {
		if e-j == wordReach || !r.inRun(s[e]) {
			return true
		}
	}
	return false
}

func (b *BodyRedactor) wordAt(at int, f string) bool {
	i := at - b.seenAt
	return i >= 0 && i+len(f) <= len(b.seen) && b.seen[i:i+len(f)] == f && b.r.settledWord(b.seen, i, i+len(f), b.seenAt == 0, b.final)
}

// Flush returns the redacted text the BodyRedactor still holds, for the end of the body. It holds
// nothing after.
func (b *BodyRedactor) Flush() string {
	if b == nil || b.r == nil || len(b.r.forms) == 0 {
		return ""
	}
	rest, lead := "", ""
	if b.r.fffd {
		rest = b.fixUTF8("", true)
	}
	if b.words {
		b.final = true
		lead = b.drain()
	}
	s := b.held + rest
	b.fed += len(rest)
	b.root = s
	defer func() { b.root = "" }()
	if b.drop {
		return lead + b.dropping(s, len(b.held), true)
	}
	if b.cont {
		return lead + b.follow(s, true)
	}
	if b.num != numNone {
		return lead + b.writeNum(s, len(b.held), true)
	}
	return lead + b.emit(s, true)
}

func (b *BodyRedactor) fixUTF8(piece string, final bool) string {
	s := b.partial + piece
	b.partial = ""
	if !final {
		for k := 1; k <= min(utf8.UTFMax-1, len(s)); k++ {
			if c := s[len(s)-k]; utf8.RuneStart(c) {
				if c >= utf8.RuneSelf && !utf8.FullRuneInString(s[len(s)-k:]) {
					s, b.partial = s[:len(s)-k], s[len(s)-k:]
				}
				break
			}
		}
	}
	if utf8.ValidString(s) {
		return s
	}
	var out strings.Builder
	for i := 0; i < len(s); {
		c, n := utf8.DecodeRuneInString(s[i:])
		if c == utf8.RuneError && n == 1 {
			out.WriteRune(utf8.RuneError)
		} else {
			out.WriteString(s[i : i+n])
		}
		i += n
	}
	return out.String()
}

func (b *BodyRedactor) dropRun(t string) int {
	for i := 0; i < len(t); i++ {
		c := t[i]
		if utf8.RuneStart(c) && (!b.spells(c) || b.stretch >= b.maxStretch()) {
			return i
		}
		if c == '\\' || c == '%' {
			b.stretch = 0
		} else {
			b.stretch++
		}
	}
	return len(t)
}

func (b *BodyRedactor) emit(s string, final bool) string {
	skip, cut := b.parse(s, b.sent, final)
	delim, longNum := 0, false
	if !final {
		if delim, longNum = b.longNumberDelim(s, skip, cut); !longNum {
			cut = b.numberStart(s, cut)
		}
	}
	hold, end, inside := b.escapes(s, b.sent, cut, final)
	if inside < hold && len(s)-inside <= b.escapeHold() {
		hold = inside
	}
	if skip = max(skip, end); hold > b.sent {
		hold = max(hold, skip)
	}
	var lead string
	if skip > b.sent && !b.numTail {
		lead = Redacted
	}
	if longNum && delim >= skip && hold > delim && inside > delim && !b.crossesEscape(s, skip, delim) {
		prefix := b.str(s, skip, delim+1)
		b.held, b.sent, b.numTail = "", 0, false
		if strings.HasSuffix(prefix, s[delim:delim+1]) {
			b.num = numReady
			return lead + prefix + b.writeNum(s[delim+1:], 0, false)
		}
		return lead + prefix + b.emit(s[delim+1:], false)
	}
	if hold < cut {
		if len(s)-hold > b.escapeHold() {
			b.numTail = false
			return b.replaceSpelling(s, skip, hold, lead)
		}
		if cut = b.numberStart(s, hold); cut > b.sent {
			cut = max(cut, skip)
		}
	}
	if cut <= b.sent {
		b.held, b.sent = strings.Clone(s[cut:]), b.sent-cut
		if b.sent == 0 {
			b.numTail = false
		}
		return ""
	}
	b.numTail = false
	if cut < skip {
		b.held, b.sent = strings.Clone(s[b.sent:]), skip-b.sent
		return lead
	}
	out := b.str(s, skip, cut)
	b.held, b.sent = strings.Clone(s[cut:]), 0
	if cut < len(s) {
		if whole := b.str(s, skip, len(s)); whole != out+b.str(s, cut, len(s)) {
			j := 0
			for j < len(b.held) && !(utf8.RuneStart(b.held[j]) && strings.HasSuffix(whole, b.held[j:])) {
				j++
			}
			if j < len(b.held) && whole[:len(whole)-(len(b.held)-j)] != b.str(s, skip, cut+j) {
				j = len(b.held)
			}
			b.sent = j
			return lead + whole[:len(whole)-(len(b.held)-j)]
		}
	}
	return lead + out
}

func (b *BodyRedactor) str(s string, lo, hi int) string {
	c := around{pieces: true}
	if at, ok := b.at(s); ok {
		c.body, c.at = b, at+lo
	}
	return b.r.text(s[lo:hi], 0, c)
}

func (b *BodyRedactor) at(s string) (int, bool) {
	k := len(b.root) - len(s)
	if !b.words || k < 0 || len(s) == 0 || unsafe.StringData(b.root[k:]) != unsafe.StringData(s) {
		return 0, false
	}
	return b.fed - len(s), true
}

func (b *BodyRedactor) replaceSpelling(s string, skip, at int, lead string) string {
	out := lead
	if at > skip {
		out += b.str(s, skip, at)
	}
	b.cont, b.next, b.sent = true, nil, len(s)-at
	return out + Redacted + b.follow(s[at:], false)
}

func (b *BodyRedactor) follow(s string, final bool) string {
	dropped := b.sent
	root, ls, over := b.walk(s, false, final)
	if over {
		return b.blind(s, dropped, final)
	}
	ls = append([]layer{root}, ls...)
	y, undecided := dropped, false
	for _, l := range ls {
		for _, rest := range b.next {
			switch {
			case strings.HasPrefix(l.d, rest):
				y = max(y, l.at(len(rest)-1).hi())
			case strings.HasPrefix(rest, l.d):
				undecided = !final
				if final {
					y = len(s)
				}
			}
		}
	}
	for moved := true; moved && !undecided; {
		moved = false
		for _, l := range ls {
			if l.open < y {
				undecided = true
				break
			}
			for _, f := range b.r.forms {
				for off := 0; ; off++ {
					k := strings.Index(l.d[off:], f)
					if k < 0 {
						break
					}
					off += k
					if a, e := l.at(off).lo(), l.at(off+len(f)-1).hi(); a < y && e > y {
						y, moved = e, true
					}
				}
			}
			if k := b.startsForm(l.d); !final && k < len(l.d) && l.at(k).lo() < y {
				undecided = true
				break
			}
			if l.spans != nil {
				if k := endsAfter(l.spans, y); k < len(l.spans) && l.spans[k].lo() < y {
					y, moved = l.spans[k].hi(), true
				}
			}
		}
	}
	if !undecided {
		b.cont, b.next, b.held, b.sent = false, nil, "", 0
		return b.emit(s[y:], final)
	}
	g := len(s)
	for _, l := range ls {
		g = min(g, l.open)
	}
	if g = b.outside(s, 0, ls[1:], g); len(s)-g > b.escapeHold() {
		return b.blind(s, len(s), final)
	}
	next := map[string]bool{}
	for _, l := range ls {
		m := g
		if l.spans != nil {
			m = endsAfter(l.spans, g)
		}
		for _, rest := range b.next {
			if len(rest) > m && strings.HasPrefix(rest, l.d[:m]) {
				next[rest[m:]] = true
			}
		}
		for k := max(0, m-len(b.r.forms[0])+1); k < m; k++ {
			for _, f := range b.r.byFirst[l.d[k]] {
				if len(f) > m-k && strings.HasPrefix(f, l.d[k:m]) {
					next[f[m-k:]] = true
				}
			}
		}
	}
	b.next = slices.Sorted(maps.Keys(next))
	b.held, b.sent = strings.Clone(s[g:]), len(s)-g
	return ""
}

func (b *BodyRedactor) blind(s string, from int, final bool) string {
	b.cont, b.next = false, nil
	b.stretch = from - (strings.LastIndexAny(s[:from], `\%`) + 1)
	return b.dropping(s, from, final)
}

func (b *BodyRedactor) dropping(s string, from int, final bool) string {
	keep := len(b.r.forms[0]) - 1
	q := from + b.dropRun(s[from:])
	if q == len(s) && !final {
		b.drop, b.held, b.sent = true, strings.Clone(s[max(0, q-keep):]), 0
		return ""
	}
	b.drop, b.held, b.sent = false, "", 0
	k := q
	if q < len(s) && b.stretch >= b.maxStretch() {
		k, b.sent = max(0, q-keep), q-max(0, q-keep)
	}
	return b.emit(s[k:], final)
}

func (b *BodyRedactor) escapes(s string, sent, cut int, final bool) (hold, end, inside int) {
	hold, base, inside := len(s), 0, cut
	if sent == 0 {
		if final || !strings.ContainsAny(s[max(0, len(s)-b.escapeWindow()):], `\%`) {
			return hold, 0, cut
		}
		base = b.spelling(s)
	}
	t := s[base:]
	var ls []layer
	defer func() { inside, hold = b.outside(t, base, ls, inside), b.outside(t, base, ls, hold) }()
	if !b.r.liveEscape(t) && (final || openEscape(t, allEscapes) == len(t) && openEscape(t, jsonEscapes) == len(t) &&
		openEscape(t, percentEscapes) == len(t)) {
		return hold, 0, inside
	}
	root, ls, over := b.walk(t, !b.numTail, final)
	if over {
		if final {
			return len(s), b.spellsFrom(s, sent), inside
		}
		if end = b.spellsFrom(s, sent); end == len(s) {
			end = 0
		}
		return b.spelling(s), end, inside
	}
	for _, c := range ls {
		if !final {
			hold = min(hold, base+c.open)
			if k := b.startsForm(c.d); k < len(c.d) {
				hold = min(hold, base+c.at(k).lo())
			}
		}
	}
	if sent > 0 {
		from, past := b.past(append([]layer{root}, ls...), sent)
		if past > hold {
			hold = min(hold, from)
		}
		if end = past; end == sent {
			end = 0
		}
	}
	return hold, end, inside
}

type layer struct {
	d     string
	spans []span
	open  int
	live  bool
	tail  string
}

type decodedKey struct{ head, end string }

const keyEnd = 64

func keyOf(d, tail string) decodedKey {
	if len(tail) >= keyEnd {
		d, tail = d+tail, ""
	}
	k := max(0, len(d)+len(tail)-keyEnd)
	if tail == "" {
		return decodedKey{d[:k], d[k:]}
	}
	return decodedKey{d[:k], d[k:] + tail}
}

func (l layer) at(i int) span {
	if l.spans == nil {
		return newSpan(i, i+1)
	}
	return l.spans[i]
}

func (b *BodyRedactor) walk(t string, replace, final bool) (root layer, ls []layer, over bool) {
	root = layer{d: t, open: len(t), live: b.r.liveEscape(t)}
	if replace && b.r.holds(t) {
		root.d, root.spans = b.replaced(t)
	}
	type key struct {
		d, tail string
		open    int
	}
	decoded := map[decodedKey]bool{keyOf(root.d, ""): true}
	seen := map[key]bool{}
	frontier := []layer{root}
	for depth := 0; depth < maxDepth && len(frontier) > 0; depth++ {
		var next []layer
		for _, l := range frontier {
			kinds := []int{allEscapes}
			if strings.IndexByte(l.d, '\\') >= 0 && strings.IndexByte(l.d, '%') >= 0 {
				kinds = append(kinds, jsonEscapes, percentEscapes)
			}
			for _, kind := range kinds {
				p := len(l.d)
				if !final {
					p = openEscape(l.d, kind)
				}
				if !l.live && p == len(l.d) {
					continue
				}
				c := layer{d: l.d[:p], open: l.open}
				if l.spans != nil {
					c.spans = l.spans[:p]
				}
				if p < len(l.d) {
					c.open = l.at(p).lo()
				}
				changed, tailChanged := false, false
				if l.live {
					c.d, c.spans, changed = unescapeLayer(c.d, c.spans, true, kind)
					c.live = b.r.liveEscape(c.d)
				}
				if rest := l.d[p:] + l.tail; rest != "" {
					c.tail, _, tailChanged = unescapeLayer(rest, nil, false, kind)
				}
				if !changed && p == len(l.d) || seen[key{c.d, c.tail, c.open}] {
					continue
				}
				seen[key{c.d, c.tail, c.open}] = true
				if changed || tailChanged {
					if decoded[keyOf(c.d, c.tail)] = true; len(decoded) > maxDecodings {
						return root, ls, true
					}
				}
				next = append(next, c)
				ls = append(ls, c)
			}
		}
		frontier = next
	}
	return root, ls, false
}

func (b *BodyRedactor) spelling(s string) int {
	i := len(s)
	for i > 0 && b.spells(s[i-1]) {
		i--
	}
	for i < len(s) && !utf8.RuneStart(s[i]) {
		i++
	}
	return i
}

func (b *BodyRedactor) outside(t string, base int, ls []layer, pos int) int {
	for moved := true; moved && pos > base && pos < base+len(t); {
		moved = false
		for k := -1; k < len(ls); k++ {
			d, m, from := t, pos-base, func(i int) int { return i }
			if k >= 0 {
				l := ls[k]
				d, from = l.d, func(i int) int { return l.at(i).lo() }
				if m = endsAfter(l.spans, pos-base); m < len(l.spans) && base+l.spans[m].lo() < pos {
					pos, moved = base+l.spans[m].lo(), true
					break
				}
			}
			if i, _ := escapeHolding(d, m); i < m {
				pos, moved = base+from(i), true
				break
			}
		}
	}
	return pos
}

func escapeHolding(d string, m int) (int, int) {
	for _, kind := range []int{allEscapes, jsonEscapes, percentEscapes} {
		i := 0
		if strings.IndexByte(d[max(0, m-12):m], '\\') < 0 {
			i = max(0, m-2)
			for i < m && d[i] != '%' {
				i++
			}
		}
		for i < m {
			_, n := escapeAt(d, i, kind)
			if i+n > m {
				return i, i + n
			}
			i += max(n, 1)
		}
	}
	return m, m
}

func (b *BodyRedactor) past(ls []layer, pos int) (from, end int) {
	from = pos
	for moved := true; moved; {
		moved = false
		for _, l := range ls {
			m := min(pos, len(l.d))
			if l.spans != nil {
				if m = endsAfter(l.spans, pos); m < len(l.spans) && l.spans[m].lo() < pos {
					from, pos, moved = min(from, l.spans[m].lo()), l.spans[m].hi(), true
					continue
				}
			}
			if i, e := escapeHolding(l.d, m); i < m {
				from, pos, moved = min(from, l.at(i).lo()), l.at(e-1).hi(), true
				continue
			}
			for _, f := range b.r.forms {
				for off := 0; ; {
					k := strings.Index(l.d[off:], f)
					if k < 0 {
						break
					}
					k += off
					if a, e := l.at(k).lo(), l.at(k+len(f)-1).hi(); a < pos && pos < e {
						from, pos, moved = min(from, a), e, true
					}
					off = k + 1
				}
			}
		}
	}
	return from, pos
}

func (b *BodyRedactor) spellsFrom(s string, sent int) int {
	if sent == 0 {
		return 0
	}
	end := sent
	for end < len(s) && b.spells(s[end]) {
		end++
	}
	return end
}

func (b *BodyRedactor) startsForm(d string) int {
	for k := max(0, len(d)-len(b.r.forms[0])+1); k < len(d); k++ {
		for _, f := range b.r.byFirst[d[k]] {
			if len(f) > len(d)-k && strings.HasPrefix(f, d[k:]) {
				return k
			}
		}
	}
	return len(d)
}

func (b *BodyRedactor) replaced(t string) (string, []span) {
	out := make([]byte, 0, len(t))
	spans := make([]span, 0, len(t))
	for i := 0; i < len(t); {
		n := 0
		for _, f := range b.r.byFirst[t[i]] {
			if strings.HasPrefix(t[i:], f) {
				n = len(f)
				break
			}
		}
		if n == 0 {
			out, spans = append(out, t[i]), append(spans, newSpan(i, i+1))
			i++
			continue
		}
		out = append(out, Redacted...)
		for range len(Redacted) {
			spans = append(spans, newSpan(i, i+n))
		}
		i += n
	}
	return string(out), spans
}

func openEscape(s string, kinds int) int {
	if kinds&jsonEscapes == 0 || strings.IndexByte(s[max(0, len(s)-12):], '\\') < 0 {
		for i := max(0, len(s)-2); kinds&percentEscapes != 0 && i < len(s); i++ {
			if s[i] == '%' && canGrow(s, i, kinds) {
				return i
			}
		}
		return len(s)
	}
	for i := 0; i < len(s); {
		if canGrow(s, i, kinds) {
			return i
		}
		_, n := escapeAt(s, i, kinds)
		i += max(n, 1)
	}
	return len(s)
}

func canGrow(s string, i int, kinds int) bool {
	rest := s[i+1:]
	switch {
	case s[i] == '%' && kinds&percentEscapes != 0:
		return len(rest) < 2 && allHex(rest)
	case s[i] != '\\' || kinds&jsonEscapes == 0:
		return false
	case rest == "":
		return true
	case rest[0] != 'u':
		return false
	case len(rest) < 5:
		return allHex(rest[1:])
	}
	r1, ok := hex4(s, i+2)
	if !ok || r1 < 0xD800 || r1 > 0xDBFF {
		return false
	}
	next := s[i+6:]
	if len(next) >= 6 {
		return false
	}
	for k := range len(next) {
		if c := next[k]; !(k == 0 && c == '\\' || k == 1 && c == 'u' || k == 2 && (c == 'd' || c == 'D') ||
			k == 3 && strings.IndexByte("cdefCDEF", c) >= 0 || k >= 4 && isHex(c)) {
			return false
		}
	}
	return true
}

func allHex(s string) bool {
	for i := range len(s) {
		if !isHex(s[i]) {
			return false
		}
	}
	return true
}

func (b *BodyRedactor) parse(s string, sent int, final bool) (skip, cut int) {
	skip = sent
	for i := 0; i < len(s); {
		rest, n := s[i:], 0
		for _, f := range b.r.byFirst[s[i]] {
			if len(f) > len(rest) {
				if !final && strings.HasPrefix(f, rest) {
					return skip, i
				}
			} else if strings.HasPrefix(rest, f) {
				n = len(f)
				break
			}
		}
		if i < sent && i+n > sent {
			skip = i + n
		}
		i += max(n, 1)
	}
	return skip, len(s)
}

func (b *BodyRedactor) numberStart(s string, cut int) int {
	if !b.r.numeric {
		return cut
	}
	c := cut
	for c > 0 && strings.IndexByte(numberChars, s[c-1]) >= 0 {
		c--
	}
	if c < cut && s[c] != '-' && (s[c] < '0' || s[c] > '9') {
		return cut
	}
	t := strings.TrimRight(s[:c], " \t\r\n")
	if t == "" || strings.IndexByte(":[,", t[len(t)-1]) < 0 || cut-(len(t)-1) > maxNumberHold {
		return cut
	}
	c = len(t) - 1
	last := 0
	for i := 0; i <= c && i < len(s); {
		last = i
		n := 0
		for _, f := range b.r.byFirst[s[i]] {
			if len(f) <= len(s)-i && strings.HasPrefix(s[i:], f) {
				n = len(f)
				break
			}
		}
		i += max(n, 1)
	}
	return last
}

func (b *BodyRedactor) longNumberDelim(s string, skip, cut int) (int, bool) {
	if !b.r.numeric {
		return 0, false
	}
	c := cut
	for c > 0 && strings.IndexByte(numberChars, s[c-1]) >= 0 {
		c--
	}
	if c < cut && s[c] != '-' && (s[c] < '0' || s[c] > '9') {
		return 0, false
	}
	if cut < len(s) {
		rest := s[cut:]
		if c == cut {
			rest = strings.TrimLeft(rest, " \t\r\n")
			if rest != "" && rest[0] != '-' && (rest[0] < '0' || rest[0] > '9') {
				return 0, false
			}
		}
		for i := range len(rest) {
			if strings.IndexByte(numberChars, rest[i]) < 0 {
				return 0, false
			}
		}
	}
	t := strings.TrimRight(s[:c], " \t\r\n")
	if t == "" || strings.IndexByte(":[,", t[len(t)-1]) < 0 {
		return 0, false
	}
	delim := len(t) - 1
	if cut-delim <= maxNumberHold || delim < skip {
		return 0, false
	}
	for i := 0; i <= delim; {
		n := 0
		for _, f := range b.r.byFirst[s[i]] {
			if len(f) <= len(s)-i && strings.HasPrefix(s[i:], f) {
				n = len(f)
				break
			}
		}
		if i == delim {
			if n > 0 {
				return 0, false
			}
			return delim, true
		}
		i += max(n, 1)
		if i > delim {
			return 0, false
		}
	}
	return 0, false
}

func (b *BodyRedactor) writeNum(s string, from int, final bool) string {
	switch b.num {
	case numRedacted:
		keep := len(b.r.forms[0]) - 1
		q := from
		for q < len(s) && strings.IndexByte(numberChars, s[q]) >= 0 {
			q++
		}
		if q == len(s) && !final {
			b.held, b.sent = strings.Clone(s[max(0, q-keep):]), 0
			return ""
		}
		if q == len(s) {
			b.num, b.held, b.sent = numNone, "", 0
			return ""
		}
		return b.emitAfterNum(s, q, strings.IndexByte(",]} \t\r\n", s[q]) >= 0, final)

	case numReady:
		ws := 0
		for ws < len(s) && strings.IndexByte(" \t\r\n", s[ws]) >= 0 {
			ws++
		}
		if ws == len(s) {
			if final {
				b.num, b.held, b.sent = numNone, "", 0
				return b.emit(s, true)
			}
			if len(s) <= maxNumberHold {
				b.held, b.sent = strings.Clone(s), 0
				return ""
			}
			_, cut := b.parse(s, 0, false)
			if b.r.holds(s[:cut]) {
				b.num, b.held, b.sent = numNone, "", 0
				return b.emit(s, false)
			}
			b.held, b.sent = strings.Clone(s[cut:]), 0
			return s[:cut]
		}
		if s[ws] != '-' && (s[ws] < '0' || s[ws] > '9') || ws > 0 && !b.cleanPrefix(s, ws) {
			b.num, b.held, b.sent = numNone, "", 0
			return b.emit(s, final)
		}
		numEnd := ws
		for numEnd < len(s) && strings.IndexByte(numberChars, s[numEnd]) >= 0 {
			numEnd++
		}
		if numEnd < len(s) || final {
			if numEnd < len(s) && strings.IndexByte(",]} \t\r\n", s[numEnd]) < 0 {
				b.num, b.held, b.sent = numNone, "", 0
				return b.emit(s, final)
			}
			if b.r.holds(s[ws:numEnd]) {
				return s[:ws] + "0" + b.emitAfterNum(s, numEnd, true, final)
			}
			b.num, b.held, b.sent = numNone, "", 0
			return b.emit(s, final)
		}
		if len(s) <= maxNumberHold {
			b.held, b.sent = strings.Clone(s), 0
			return ""
		}
		lead, num := s[:ws], s[ws:]
		if len(num) <= maxNumberHold {
			b.held, b.sent = strings.Clone(num), 0
			return lead
		}
		if b.r.holds(num) {
			keep := len(b.r.forms[0]) - 1
			b.num = numRedacted
			b.held, b.sent = strings.Clone(num[max(0, len(num)-keep):]), 0
			return lead + "0"
		}
		_, cut := b.parse(num, 0, false)
		cut, ok := numberCut(num, cut, true)
		if !ok {
			b.num, b.held, b.sent = numNone, "", 0
			return lead + b.emit(num, false)
		}
		if cut == 0 {
			b.held, b.sent = strings.Clone(num), 0
			return lead
		}
		b.num = numDigits
		b.held, b.sent = strings.Clone(num[cut:]), 0
		return lead + num[:cut]

	case numDigits:
		numEnd := 0
		for numEnd < len(s) && strings.IndexByte(numberChars, s[numEnd]) >= 0 {
			numEnd++
		}
		if numEnd < len(s) || final {
			if b.r.holds(s[:numEnd]) {
				if numEnd < len(s) && strings.IndexByte(",]} \t\r\n", s[numEnd]) < 0 {
					b.num, b.held, b.sent = numNone, "", 0
					return b.emit(s, final)
				}
				return b.emitAfterNum(s, numEnd, true, final)
			}
			b.num, b.held, b.sent = numNone, "", 0
			return b.emit(s, final)
		}
		if b.r.holds(s) {
			keep := len(b.r.forms[0]) - 1
			b.num = numRedacted
			b.held, b.sent = strings.Clone(s[max(0, len(s)-keep):]), 0
			return ""
		}
		_, cut := b.parse(s, 0, false)
		cut, ok := numberCut(s, cut, false)
		if !ok {
			b.num, b.held, b.sent = numNone, "", 0
			return b.emit(s, false)
		}
		b.held, b.sent = strings.Clone(s[cut:]), 0
		return s[:cut]
	}
	b.num = numNone
	return b.emit(s, final)
}

func (b *BodyRedactor) emitAfterNum(s string, end int, numTail, final bool) string {
	b.num, b.held, b.sent = numNone, "", 0
	if end == len(s) {
		return ""
	}
	keep := len(b.r.forms[0]) - 1
	k := max(0, end-keep)
	b.sent, b.numTail = end-k, numTail
	return b.emit(s[k:], final)
}

func (b *BodyRedactor) cleanPrefix(s string, pos int) bool {
	for i := range pos {
		for _, f := range b.r.byFirst[s[i]] {
			if len(f) <= len(s)-i && strings.HasPrefix(s[i:], f) || len(f) > len(s)-i && strings.HasPrefix(f, s[i:]) {
				return false
			}
		}
	}
	return true
}

func (b *BodyRedactor) crossesEscape(s string, skip, delim int) bool {
	if !b.spells(s[delim]) {
		return false
	}
	start := skip + b.spelling(s[skip:delim+1])
	pos := delim + 1 - start
	if pos > b.escapeHold() {
		return true
	}
	seg := s[start:min(len(s), delim+len(b.r.forms[0]))]
	if !b.r.liveEscape(seg[:pos]) {
		return false
	}
	hit, over := b.r.decodings(seg, true, func(d string, spans []span) bool {
		for _, f := range b.r.forms {
			for off := 0; ; {
				k := strings.Index(d[off:], f)
				if k < 0 {
					break
				}
				k += off
				if spans[k].lo() < pos && spans[k+len(f)-1].hi() > pos {
					return true
				}
				off = k + 1
			}
		}
		return false
	})
	return hit || over
}

func numberCut(s string, cut int, allowSign bool) (int, bool) {
	i := cut
	for i > 0 && (s[i-1] < '0' || s[i-1] > '9') {
		i--
	}
	tail := s[i:cut]
	switch len(tail) {
	case 0:
		return cut, true
	case 1:
		if tail[0] == '.' || tail[0] == 'e' || tail[0] == 'E' || allowSign && i == 0 && tail[0] == '-' {
			return i, true
		}
	case 2:
		if (tail[0] == 'e' || tail[0] == 'E') && (tail[1] == '+' || tail[1] == '-') {
			return i, true
		}
	}
	return cut, false
}

func (r *Redactor) usage(u *llm.Usage) *llm.Usage {
	if u == nil {
		return nil
	}
	c := *u
	c.Raw = r.raw(c.Raw)
	return &c
}
