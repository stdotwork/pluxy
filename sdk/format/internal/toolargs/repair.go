package toolargs

import (
	"bytes"
	"encoding/json"
	"math/big"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

type member struct {
	key string
	val json.RawMessage
}

// Repair returns args with every value the schema refuses put right where only one reading of it is
// possible. It returns args itself when there is nothing to change.
func (s *Schema) Repair(args []byte) []byte {
	args = bytes.TrimSpace(args)
	if s == nil || !json.Valid(args) {
		return args
	}
	if fixed, ok := s.fix(args); ok {
		return fixed
	}
	return args
}

func (s *Schema) fix(v json.RawMessage) (fixed json.RawMessage, changed bool) {
	sh := s.shape()
	k := kindOf(v)
	if sh.kinds&k == 0 {
		if v, changed = s.convert(v, k, sh); !changed {
			return v, false
		}
		k = kindOf(v)
	}
	switch k {
	case text:
		if one, ok := listed(v, sh.enum); ok {
			return one, true
		}
	case integer:
		if sh.kinds&number == 0 {
			if n, ok := wholeNumber(v); ok {
				return n, true
			}
		}
	case object:
		if sh.props == nil {
			break
		}
		members, ok := membersOf(v)
		if !ok {
			break
		}
		if members, ok = s.fixMembers(sh, members); ok {
			return encodeMembers(members), true
		}
	case array:
		if _, ok := sh.items.(map[string]any); !ok {
			break
		}
		var list []json.RawMessage
		if json.Unmarshal(v, &list) != nil {
			break
		}
		items, touched := s.child(sh.items), false
		for i := range list {
			one, ok := items.fix(list[i])
			if ok {
				list[i], touched = one, true
			}
		}
		if touched {
			return encodeList(list), true
		}
	}
	return v, changed
}

func (s *Schema) convert(v json.RawMessage, k kinds, sh shape) (json.RawMessage, bool) {
	var str string
	switch k {
	case text:
		_ = json.Unmarshal(v, &str)
		if read, ok := readText(strings.TrimSpace(str), sh.kinds); ok {
			return read, true
		}
	case integer, number, boolean:
		if sh.kinds&text != 0 {
			return encode(string(v)), true
		}
	case object:
		if sh.kinds&text != 0 {
			return encode(string(v)), true
		}
	case array:
		var list []json.RawMessage
		if json.Unmarshal(v, &list) == nil && len(list) == 1 && sh.kinds&kindOf(list[0]) != 0 {
			return list[0], true
		}
		return v, false
	case null:
		return v, false
	}
	if sh.kinds&array != 0 {
		if _, ok := sh.items.(map[string]any); ok {
			items := s.child(sh.items)
			if one, _ := items.fix(v); items.shape().kinds&kindOf(one) != 0 {
				return encodeList([]json.RawMessage{one}), true
			}
		}
	}
	return v, false
}

var jsonNumber = regexp.MustCompile(`^-?(0|[1-9][0-9]*)(\.[0-9]+)?([eE][+-]?[0-9]+)?$`)

func readText(s string, want kinds) (json.RawMessage, bool) {
	if s == "" {
		return nil, false
	}
	raw := json.RawMessage(s)
	switch {
	case s[0] == '{' || s[0] == '[':
		return raw, json.Valid(raw) && want&kindOf(raw) != 0
	case jsonNumber.MatchString(s):
		return raw, want&kindOf(raw) != 0
	case strings.EqualFold(s, "true") || strings.EqualFold(s, "false"):
		return json.RawMessage(strings.ToLower(s)), want&boolean != 0
	case s == "null":
		return raw, want&null != 0
	}
	return nil, false
}

func (s *Schema) fixMembers(sh shape, members []member) ([]member, bool) {
	out, held, changed := make([]member, 0, len(members)), []int{}, false
	present := map[string]bool{}
	for _, m := range members {
		if !sh.declares(m.key) {
			held = append(held, len(out))
			out = append(out, m)
			continue
		}
		v, keep, touched := s.fixMember(sh, m)
		changed = changed || touched || !keep
		if keep {
			present[m.key] = true
			out = append(out, member{m.key, v})
		}
	}
	if len(held) == 0 {
		return out, changed
	}
	unknown := make([]member, len(held))
	for i, at := range held {
		unknown[i] = out[at]
	}
	settled, keep := s.settle(sh, present, unknown)
	for i := len(held) - 1; i >= 0; i-- {
		at := held[i]
		switch {
		case !keep[i]:
			out, changed = slices.Delete(out, at, at+1), true
		case settled[i].key != unknown[i].key:
			out[at], changed = settled[i], true
		}
	}
	return out, changed
}

func (s *Schema) fixMember(sh shape, m member) (v json.RawMessage, keep, changed bool) {
	child := s.child(sh.props[m.key])
	if kindOf(m.val) == null && !sh.needs(m.key) && child.shape().kinds&null == 0 {
		return nil, false, true
	}
	v, changed = child.fix(m.val)
	return v, true, changed
}

// settle names the members the schema does not declare as it does, when one declared name is clearly
// meant, and says which of the others to leave out.
func (s *Schema) settle(sh shape, present map[string]bool, unknown []member) ([]member, []bool) {
	out, keep := slices.Clone(unknown), make([]bool, len(unknown))
	rename := func(means func(from, to string) bool, open bool) {
		taken := map[string]int{}
		meant := make([]string, len(unknown))
		for i, u := range unknown {
			if out[i].key != u.key {
				continue
			}
			for to := range sh.props {
				if present[to] || !sh.needs(to) && !(open && sh.closed) || !means(u.key, to) {
					continue
				}
				if meant[i] != "" {
					meant[i] = ""
					break
				}
				meant[i] = to
			}
			if meant[i] != "" {
				taken[meant[i]]++
			}
		}
		for i, to := range meant {
			if to == "" || taken[to] != 1 {
				continue
			}
			child := s.child(sh.props[to])
			if v, _ := child.fix(unknown[i].val); child.shape().kinds&kindOf(v) != 0 {
				out[i], present[to] = member{to, v}, true
			}
		}
	}
	rename(func(from, to string) bool { return plain(from) == plain(to) }, true)
	rename(sameMeaning, false)
	for i, m := range out {
		keep[i] = m.key != unknown[i].key || !sh.closed || !saysNothing(m)
	}
	return out, keep
}

var agentNotes = []string{"toolaction", "toolsummary", "waitforprevioustools"}

func saysNothing(m member) bool {
	return string(m.val) == "null" || string(m.val) == `""` || slices.Contains(agentNotes, plain(m.key))
}

func plain(name string) string { return strings.Join(words(name), "") }

func words(name string) []string {
	var out []string
	var cur []rune
	end := func() {
		if len(cur) > 0 {
			out, cur = append(out, string(cur)), nil
		}
	}
	lower := false
	for _, r := range name {
		switch {
		case !unicode.IsLetter(r) && !unicode.IsDigit(r):
			end()
		case unicode.IsUpper(r) && lower:
			end()
			fallthrough
		default:
			cur = append(cur, unicode.ToLower(r))
		}
		lower = unicode.IsLower(r) || unicode.IsDigit(r)
	}
	end()
	return out
}

var (
	otherWords = map[string]string{"cmd": "command", "query": "pattern", "regex": "pattern", "filename": "file"}
	fillers    = []string{"absolute", "code", "full", "line", "search", "target"}
	places     = []string{"dir", "directory", "file", "folder"}
)

func meaning(name string) []string {
	all := words(name)
	for i, w := range all {
		if w = strings.TrimSuffix(w, "s"); otherWords[w] != "" {
			w = otherWords[w]
		}
		all[i] = w
	}
	if kept := slices.DeleteFunc(slices.Clone(all), func(w string) bool { return slices.Contains(fillers, w) }); len(kept) > 0 {
		return kept
	}
	return all
}

func sameMeaning(from, to string) bool {
	a, b := meaning(from), meaning(to)
	within := func(a, b []string, extra []string) bool {
		return !slices.ContainsFunc(a, func(w string) bool { return !slices.Contains(b, w) && !slices.Contains(extra, w) })
	}
	return len(a) > 0 && len(b) > 0 && (within(a, b, nil) || within(b, a, nil) && within(a, b, places))
}

func listed(v json.RawMessage, enum []string) (json.RawMessage, bool) {
	var s string
	if len(enum) == 0 || json.Unmarshal(v, &s) != nil || slices.Contains(enum, s) {
		return nil, false
	}
	found := ""
	for _, e := range enum {
		if plain(e) == "" || plain(e) != plain(s) {
			continue
		}
		if found != "" && found != e {
			return nil, false
		}
		found = e
	}
	return encode(found), found != ""
}

func kindOf(v json.RawMessage) kinds {
	if len(v) == 0 {
		return 0
	}
	switch v[0] {
	case '{':
		return object
	case '[':
		return array
	case '"':
		return text
	case 't', 'f':
		return boolean
	case 'n':
		return null
	}
	if !bytes.ContainsAny(v, ".eE") {
		return integer
	}
	if _, ok := wholeNumber(v); ok {
		return integer
	}
	return number
}

func wholeNumber(lit json.RawMessage) (json.RawMessage, bool) {
	s := string(lit)
	if !strings.ContainsAny(s, ".eE") || len(s) > 40 {
		return nil, false
	}
	mantissa, exp, _ := strings.Cut(strings.ToLower(s), "e")
	if _, frac, ok := strings.Cut(mantissa, "."); ok && strings.Trim(frac, "0") != "" || len(exp) > 3 {
		return nil, false
	}
	r, ok := new(big.Rat).SetString(s)
	if !ok || !r.IsInt() || new(big.Int).Abs(r.Num()).Cmp(big.NewInt(1<<53)) > 0 ||
		r.Sign() == 0 && strings.HasPrefix(s, "-") {
		return nil, false
	}
	return json.RawMessage(r.Num().String()), true
}

func membersOf(v json.RawMessage) ([]member, bool) {
	dec := json.NewDecoder(bytes.NewReader(v))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return nil, false
	}
	var out []member
	for dec.More() {
		t, err := dec.Token()
		key, ok := t.(string)
		var val json.RawMessage
		if err != nil || !ok || dec.Decode(&val) != nil {
			return nil, false
		}
		out = append(out, member{key, val})
	}
	return out, true
}

func encodeMembers(members []member) json.RawMessage {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, m := range members {
		if i > 0 {
			b.WriteByte(',')
		}
		b.Write(encode(m.key))
		b.WriteByte(':')
		b.Write(m.val)
	}
	b.WriteByte('}')
	return b.Bytes()
}

func encodeList(list []json.RawMessage) json.RawMessage {
	return slices.Concat([]byte{'['}, bytes.Join(rawBytes(list), []byte{','}), []byte{']'})
}

func rawBytes(list []json.RawMessage) [][]byte {
	out := make([][]byte, len(list))
	for i, v := range list {
		out[i] = v
	}
	return out
}

func encode(s string) json.RawMessage {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s)
	return bytes.TrimSpace(b.Bytes())
}
