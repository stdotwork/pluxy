package toolname

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strconv"
	"strings"

	"github.com/stdotwork/pluxy/next/format/internal/clienttools"
	"github.com/stdotwork/pluxy/next/llm"
)

type Rule struct {
	MaxLen                  int
	ExtraBytes              string
	FirstLetterOrUnderscore bool
}

func (r Rule) allowed(c byte) bool {
	if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-' {
		return true
	}
	return r.ExtraBytes != "" && strings.IndexByte(r.ExtraBytes, c) >= 0
}

func isLetterOrUnderscore(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_'
}

func (r Rule) Valid(name string) bool {
	if name == "" || len(name) > r.MaxLen {
		return false
	}
	if r.FirstLetterOrUnderscore && !isLetterOrUnderscore(name[0]) {
		return false
	}
	for i := 0; i < len(name); i++ {
		if !r.allowed(name[i]) {
			return false
		}
	}
	return true
}

func (r Rule) Sanitize(name string) string {
	b := []byte(name)
	for i, c := range b {
		if !r.allowed(c) {
			b[i] = '_'
		}
	}
	if len(b) > r.MaxLen {
		b = b[:r.MaxLen]
	}
	if r.FirstLetterOrUnderscore && len(b) > 0 && !isLetterOrUnderscore(b[0]) {
		if len(b) == r.MaxLen {
			b = b[:r.MaxLen-1]
		}
		b = append([]byte{'_'}, b...)
	}
	return string(b)
}

func (r Rule) Map(req llm.Request) map[string]string {
	req, _ = clienttools.Lower(req)
	a := allocator{rule: r, to: map[string]string{}, taken: map[string]bool{}}
	var declared, called []string
	for _, t := range req.Tools {
		if t.IsFunction() {
			declared = append(declared, t.Name)
		}
	}
	for _, it := range req.Items {
		if it.Type == llm.ItemTypeToolCall && !it.Custom {
			called = append(called, it.Name)
		}
	}
	a.allocate(declared)
	a.allocate(called)
	changed := map[string]string{}
	for from, to := range a.to {
		if from != to {
			changed[from] = to
		}
	}
	return changed
}

func (r Rule) Lookup(names map[string]string, name string) string {
	if to, ok := names[name]; ok {
		return to
	}
	if name == "" || r.Valid(name) {
		return name
	}
	return r.Sanitize(name)
}

type allocator struct {
	rule  Rule
	to    map[string]string
	taken map[string]bool
}

func (a *allocator) assign(from, to string) {
	a.to[from] = to
	a.taken[to] = true
}

func (a *allocator) allocate(names []string) {
	var changed []string
	seen := map[string]bool{}
	for _, name := range names {
		if _, done := a.to[name]; done || name == "" || seen[name] {
			continue
		}
		seen[name] = true
		if a.rule.Valid(name) && !a.taken[name] {
			a.assign(name, name)
			continue
		}
		changed = append(changed, name)
	}
	count := map[string]int{}
	for _, name := range changed {
		count[a.rule.Sanitize(name)]++
	}
	var hashed []string
	for _, name := range changed {
		if base := a.rule.Sanitize(name); count[base] == 1 && !a.taken[base] {
			a.assign(name, base)
		} else {
			hashed = append(hashed, name)
		}
	}
	slices.Sort(hashed)
	baseCut := a.rule.MaxLen - 11
	for _, name := range hashed {
		base := a.rule.Sanitize(name)
		if len(base) > baseCut {
			base = base[:baseCut]
		}
		for i := 0; ; i++ {
			seed := name
			if i > 0 {
				seed += "\x00" + strconv.Itoa(i)
			}
			sum := sha256.Sum256([]byte(seed))
			if to := base + "_" + hex.EncodeToString(sum[:])[:10]; !a.taken[to] {
				a.assign(name, to)
				break
			}
		}
	}
}
