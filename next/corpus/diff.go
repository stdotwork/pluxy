package corpus

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
)

type segment struct {
	key   string
	index int
}

func parsePath(p string) ([]segment, error) {
	if p == "" {
		return nil, fmt.Errorf("empty path")
	}
	var out []segment
	for _, part := range strings.Split(p, ".") {
		key, rest := part, ""
		if i := strings.IndexByte(part, '['); i >= 0 {
			key, rest = part[:i], part[i:]
		}
		if key == "" && (len(out) == 0 || rest == "") {
			return nil, fmt.Errorf("empty key in path")
		}
		if key != "" {
			out = append(out, segment{key: key, index: -1})
		}
		for rest != "" {
			if rest[0] != '[' {
				return nil, fmt.Errorf("unexpected %q after ]", rest)
			}
			idx, after, ok := strings.Cut(rest[1:], "]")
			if !ok {
				return nil, fmt.Errorf("unclosed [")
			}
			if idx == "*" {
				out = append(out, segment{key: "*", index: -2})
			} else {
				n, err := strconv.Atoi(idx)
				if err != nil || n < 0 {
					return nil, fmt.Errorf("bad index %q", idx)
				}
				out = append(out, segment{index: n})
			}
			rest = after
		}
	}
	return out, nil
}

func formatPath(segs []segment) string {
	var b strings.Builder
	for i, s := range segs {
		switch {
		case s.index >= 0:
			fmt.Fprintf(&b, "[%d]", s.index)
		case s.index == -2:
			b.WriteString("[*]")
		default:
			if i > 0 {
				b.WriteByte('.')
			}
			b.WriteString(s.key)
		}
	}
	return b.String()
}

func covers(pattern, path []segment) bool {
	if len(pattern) > len(path) {
		return false
	}
	for i, p := range pattern {
		s := path[i]
		switch {
		case p.index == -2:
			if s.index < 0 {
				return false
			}
		case p.index >= 0:
			if s.index != p.index {
				return false
			}
		case p.key == "*":
			if s.index != -1 {
				return false
			}
		default:
			if s.index != -1 || !keyMatch(path, i, p.key) {
				return false
			}
		}
	}
	return true
}

func keyMatch(path []segment, i int, k string) bool {
	if path[i].key == k {
		return true
	}
	return i > 0 && path[i-1].index == -1 && path[i-1].key == "headers" && strings.EqualFold(path[i].key, k)
}

type Difference struct {
	Path string
	Want any
	Got  any
	segs []segment
}

type missingValue struct{}

func (missingValue) String() string { return "(absent)" }

var missing = missingValue{}

func Diff(want, got any) []Difference {
	var out []Difference
	diffValue(nil, want, got, &out)
	return out
}

func diffValue(path []segment, want, got any, out *[]Difference) {
	wm, wok := want.(map[string]any)
	gm, gok := got.(map[string]any)
	if wok && gok {
		keys := map[string]bool{}
		for k := range wm {
			keys[k] = true
		}
		for k := range gm {
			keys[k] = true
		}
		sorted := make([]string, 0, len(keys))
		for k := range keys {
			sorted = append(sorted, k)
		}
		sort.Strings(sorted)
		for _, k := range sorted {
			wv, wok := wm[k]
			gv, gok := gm[k]
			if !wok {
				wv = missing
			}
			if !gok {
				gv = missing
			}
			diffValue(append(clonePath(path), segment{key: k, index: -1}), wv, gv, out)
		}
		return
	}
	wa, wok := want.([]any)
	ga, gok := got.([]any)
	if wok && gok {
		n := max(len(wa), len(ga))
		for i := 0; i < n; i++ {
			var wv, gv any = missing, missing
			if i < len(wa) {
				wv = wa[i]
			}
			if i < len(ga) {
				gv = ga[i]
			}
			diffValue(append(clonePath(path), segment{index: i}), wv, gv, out)
		}
		return
	}
	if !reflect.DeepEqual(want, got) {
		*out = append(*out, Difference{Path: formatPath(path), Want: want, Got: got, segs: path})
	}
}

func clonePath(p []segment) []segment { return append([]segment(nil), p...) }

var upstreamKeyPattern = regexp.MustCompile(UpstreamKey + `(-[0-9]+)?`)

func LabelAccounts(o Observation) {
	labels := map[string]string{}
	ups, _ := o["upstream"].([]any)
	for _, u := range ups {
		r, _ := u.(map[string]any)
		h, _ := r["headers"].(map[string]any)
		for _, k := range slices.Sorted(maps.Keys(h)) {
			v, ok := h[k].(string)
			if !ok {
				continue
			}
			h[k] = upstreamKeyPattern.ReplaceAllStringFunc(v, func(key string) string {
				if labels[key] == "" {
					labels[key] = fmt.Sprintf("account-%d", len(labels)+1)
				}
				return labels[key]
			})
		}
	}
}

func Mask(o Observation, patterns []string) {
	replace(o, patterns, func(any) any { return "(volatile)" })
}

func replace(o Observation, patterns []string, with func(any) any) {
	for _, p := range patterns {
		segs, err := parsePath(p)
		if err != nil {
			continue
		}
		replaceAt(map[string]any(o), segs, with)
	}
}

func replaceAt(v any, segs []segment, with func(any) any) {
	if len(segs) == 0 {
		return
	}
	s, last := segs[0], len(segs) == 1
	switch c := v.(type) {
	case map[string]any:
		for k, child := range c {
			if s.index != -1 || (s.key != "*" && k != s.key && !strings.EqualFold(k, s.key)) {
				continue
			}
			if last {
				c[k] = with(child)
			} else {
				replaceAt(child, segs[1:], with)
			}
		}
	case []any:
		for i, child := range c {
			if s.index != -2 && s.index != i {
				continue
			}
			if last {
				c[i] = with(child)
			} else {
				replaceAt(child, segs[1:], with)
			}
		}
	}
}

const recordedGOOS, recordedGOARCH = "linux", "amd64"

func AsRecordedPlatform(o Observation, patterns []string) {
	if runtime.GOOS == recordedGOOS && runtime.GOARCH == recordedGOARCH {
		return
	}
	names := strings.NewReplacer(runtime.GOOS, recordedGOOS, runtime.GOARCH, recordedGOARCH)
	replace(o, patterns, func(v any) any {
		if s, ok := v.(string); ok {
			return names.Replace(s)
		}
		return v
	})
}

func SortAt(o Observation, patterns []string) {
	for _, p := range patterns {
		segs, err := parsePath(p)
		if err != nil {
			continue
		}
		sortAt(map[string]any(o), segs)
	}
}

func sortAt(v any, segs []segment) {
	if len(segs) == 0 {
		if list, ok := v.([]any); ok {
			key := func(x any) string { b, _ := json.Marshal(x); return string(b) }
			sort.SliceStable(list, func(i, j int) bool { return key(list[i]) < key(list[j]) })
		}
		return
	}
	s := segs[0]
	switch c := v.(type) {
	case map[string]any:
		for k, child := range c {
			if s.index == -1 && (s.key == "*" || k == s.key || strings.EqualFold(k, s.key)) {
				sortAt(child, segs[1:])
			}
		}
	case []any:
		for i, child := range c {
			if s.index == -2 || s.index == i {
				sortAt(child, segs[1:])
			}
		}
	}
}

func Lookup(o Observation, path string) any {
	segs, err := parsePath(path)
	if err != nil {
		return missing
	}
	return lookupSegs(o, segs)
}

func lookupSegs(o Observation, segs []segment) any {
	var v any = map[string]any(o)
	for _, s := range segs {
		switch c := v.(type) {
		case map[string]any:
			found := false
			for k, child := range c {
				if k == s.key || strings.EqualFold(k, s.key) {
					v, found = child, true
					break
				}
			}
			if !found {
				return missing
			}
		case []any:
			if s.index < 0 || s.index >= len(c) {
				return missing
			}
			v = c[s.index]
		default:
			return missing
		}
	}
	return v
}

type Verdict struct {
	Covered    map[*Exception][]Difference
	Uncovered  []Difference
	Stale      []*Exception
	WantFailed []WantFailure
}

type WantFailure struct {
	Exception *Exception
	Path      string
	Got       any
}

func (v Verdict) OK() bool {
	return len(v.Uncovered) == 0 && len(v.Stale) == 0 && len(v.WantFailed) == 0
}

func (e *Exception) pinned() bool { return len(e.Want) > 0 || e.Absent || e.Sent }

func isContainer(v any) bool {
	switch v.(type) {
	case map[string]any, []any:
		return true
	}
	return false
}

func (e *Exception) accepts(pattern []segment, d Difference) bool {
	if !covers(pattern, d.segs) {
		return false
	}
	if e.pinned() {
		return true
	}
	return len(pattern) == len(d.segs) && !isContainer(d.Want) && !isContainer(d.Got)
}

func ForEachReply(path string) []string {
	if rest, ok := strings.CutPrefix(path, "client."); ok {
		return []string{path, "then[*]." + rest}
	}
	return []string{path}
}

type Scope struct {
	Provider string
	Sent     func(anchor []segment, got Observation) ([]any, bool)
}

func Judge(want, got Observation, caseEx, globalEx []Exception) Verdict {
	return JudgeIn(Scope{}, want, got, caseEx, globalEx)
}

func JudgeIn(scope Scope, want, got Observation, caseEx, globalEx []Exception) Verdict {
	v := Verdict{Covered: map[*Exception][]Difference{}}
	type compiled struct {
		ex     *Exception
		segs   []segment
		global bool
		pins   map[string][]segment
	}
	var all []*compiled
	for i := range caseEx {
		segs, _ := parsePath(caseEx[i].Path)
		all = append(all, &compiled{&caseEx[i], segs, false, map[string][]segment{}})
	}
	for i := range globalEx {
		if p := globalEx[i].Provider; p != "" && p != scope.Provider {
			continue
		}
		for _, p := range ForEachReply(globalEx[i].Path) {
			segs, _ := parsePath(p)
			all = append(all, &compiled{&globalEx[i], segs, true, map[string][]segment{}})
		}
	}
	for _, d := range Diff(map[string]any(want), map[string]any(got)) {
		hit := false
		for _, c := range all {
			if c.ex.accepts(c.segs, d) {
				v.Covered[c.ex] = append(v.Covered[c.ex], d)
				if c.ex.pinned() {
					anchor := d.segs[:len(c.segs)]
					c.pins[formatPath(anchor)] = anchor
				}
				hit = true
				break
			}
		}
		if !hit {
			v.Uncovered = append(v.Uncovered, d)
		}
	}
	for _, c := range all {
		if !c.global && len(v.Covered[c.ex]) == 0 {
			v.Stale = append(v.Stale, c.ex)
		}
		keys := make([]string, 0, len(c.pins))
		for k := range c.pins {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			gotV := lookupSegs(got, c.pins[k])
			ok := false
			switch {
			case c.ex.Sent:
				ok = scope.sentMatches(c.pins[k], got, gotV)
			case c.ex.Absent:
				_, ok = gotV.(missingValue)
			default:
				if wantV, err := decodeValue(c.ex.Want); err == nil {
					ok = reflect.DeepEqual(wantV, gotV)
				}
			}
			if !ok {
				v.WantFailed = append(v.WantFailed, WantFailure{c.ex, k, gotV})
			}
		}
	}
	return v
}

func decodeValue(b []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var v any
	err := dec.Decode(&v)
	return v, err
}

func Show(v any) string {
	if _, ok := v.(missingValue); ok {
		return "(absent)"
	}
	b := marshalPlain(v)
	if len(b) > 300 {
		return string(b[:300]) + "…"
	}
	return string(b)
}
