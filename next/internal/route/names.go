package route

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/stdotwork/pluxy/next/llm"
)

type ModelEntry struct {
	Name         string `json:"name"`
	Alias        string `json:"alias,omitempty"`
	DisplayName  string `json:"display_name,omitempty"`
	ForceMapping bool   `json:"force_mapping,omitempty"`
}

func (m *ModelEntry) UnmarshalJSON(b []byte) error {
	if b = bytes.TrimSpace(b); len(b) > 0 && b[0] == '"' {
		*m = ModelEntry{}
		return json.Unmarshal(b, &m.Name)
	}
	type plain ModelEntry
	var p plain
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&p); err != nil {
		return fmt.Errorf("a model is a name or {\"name\": ..., \"alias\": ..., \"display_name\": ..., \"force_mapping\": ...}: %w", err)
	}
	*m = ModelEntry(p)
	return nil
}

func (m ModelEntry) MarshalJSON() ([]byte, error) {
	if !m.ForceMapping && m.DisplayName == "" && (m.Alias == "" || m.Alias == m.Name) {
		return json.Marshal(m.Name)
	}
	type plain ModelEntry
	return json.Marshal(plain(m))
}

func (m ModelEntry) public() string {
	if m.Alias != "" {
		return m.Alias
	}
	return m.Name
}

type ModelAlias struct {
	Name         string `json:"name"`
	Alias        string `json:"alias"`
	Fork         bool   `json:"fork,omitempty"`
	DisplayName  string `json:"display_name,omitempty"`
	ForceMapping bool   `json:"force_mapping,omitempty"`
}

func (a *Account) CheckNames() error {
	if err := a.checkNames(); err != nil {
		return fmt.Errorf("account %q: %w", a.ID, err)
	}
	return nil
}

func (a *Account) checkNames() error {
	for i, m := range a.Models {
		if strings.TrimSpace(m.Name) == "" {
			return fmt.Errorf("models[%d] has no name", i)
		}
	}
	for i, r := range a.ModelAlias {
		if strings.TrimSpace(r.Name) == "" || strings.TrimSpace(r.Alias) == "" {
			return fmt.Errorf("model_alias[%d] needs a name and an alias", i)
		}
	}
	if p := a.Prefix; p != "" && (strings.Contains(p, "/") || strings.TrimSpace(p) != p) {
		return errors.New("prefix must not contain \"/\" or surrounding spaces")
	}
	return nil
}

type Name struct {
	Public         string
	Upstream       string
	Base           string
	DisplayName    string
	OtherExtension bool
	forceMapped    bool
	alias          string
}

func replyModel(configured string, forceMapped bool) string {
	if !forceMapped {
		return ""
	}
	return strings.TrimSpace(configured)
}

func (a *Account) Names(catalog []string, forcePrefix bool) []Name {
	return a.names(catalog, forcePrefix)
}

func (a *Account) names(catalog []string, forcePrefix bool) []Name {
	return a.prefixed(a.baseNames(catalog), forcePrefix)
}

func (a *Account) baseNames(catalog []string) []Name {
	var base []Name
	if len(a.Models) > 0 {
		for _, m := range a.Models {
			base = append(base, Name{Public: m.public(), Upstream: m.Name, Base: m.Name, DisplayName: m.DisplayName, forceMapped: m.ForceMapping, alias: m.Alias})
		}
	} else {
		for _, id := range catalog {
			base = append(base, Name{Public: id, Upstream: id, Base: id})
		}
	}

	var out []Name
	origins := map[string]string{}
	add := func(n Name, origin string) {
		if o, ok := origins[modelKey(n.Public)]; ok && (!SameModel(o, origin) || servesUnder(out, n)) {
			return
		}
		origins[modelKey(n.Public)] = origin
		out = append(out, n)
	}
	for _, n := range base {
		if a.excluded(n.Public) {
			continue
		}
		rules := a.aliasesOf(n.Public)
		keep := len(rules) == 0
		for _, r := range rules {
			keep = keep || r.Fork
		}
		if keep {
			add(n, n.Public)
		}
		for _, r := range rules {
			add(Name{Public: r.Alias, Upstream: n.Upstream, Base: n.Public, DisplayName: cmp.Or(r.DisplayName, n.DisplayName), forceMapped: r.ForceMapping, alias: n.alias}, n.Public)
		}
	}
	return out
}

func (a *Account) prefixed(names []Name, forcePrefix bool) []Name {
	if a.Prefix == "" {
		return names
	}
	var out []Name
	for _, n := range names {
		if !forcePrefix || SameModel(n.Public, a.Prefix) {
			out = append(out, n)
		}
		p := n
		p.Public = a.Prefix + "/" + n.Public
		out = append(out, p)
	}
	return out
}

func spellings(thinking string) []string {
	if thinking == "" {
		return []string{""}
	}
	return []string{thinking, ""}
}

func SameModel(a, b string) bool { return modelKey(a) == modelKey(b) }

func modelKey(name string) string { return strings.ToLower(name) }

func nameIs(configured, model, thinking string) bool {
	if thinking == "" {
		return SameModel(configured, model)
	}
	base, suffix := llm.SplitThinkingSuffix(configured)
	return SameModel(suffix, thinking) && SameModel(base, model)
}

func named(names []Name, model, thinking string) []Name {
	for _, suffix := range spellings(thinking) {
		var out []Name
		for _, n := range names {
			if nameIs(n.Public, model, suffix) {
				out = append(out, n)
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	return nil
}

func (a *Account) resolve(model, thinking string, forcePrefix bool, catalog []string) (Name, bool) {
	n, _, miss := a.lookup(model, thinking, forcePrefix, catalog, false)
	return n, miss.Reason == ""
}

func (n Name) reply() string {
	return replyModel(n.Public, n.forceMapped)
}

func (n Name) spelledWithSuffix() bool {
	_, suffix := llm.SplitThinkingSuffix(n.Public)
	return suffix != ""
}

func routedName(model, thinking string, spelled bool) string {
	if thinking == "" || !spelled {
		return model
	}
	return model + "(" + thinking + ")"
}

type Via struct {
	Alias    string `json:"alias,omitempty"`
	Prefix   string `json:"prefix,omitempty"`
	Unlisted bool   `json:"unlisted,omitempty"`
}

type Miss struct {
	Reason string
	Rule   string
}

const (
	MissNotOffered = "not_offered"
	MissExcluded   = "excluded"
	MissAlias      = "alias"
	MissPrefix     = "prefix"
)

func (a *Account) lookup(model, thinking string, forcePrefix bool, catalog []string, explain bool) (Name, Via, Miss) {
	name, ok := a.unprefixedName(model, forcePrefix)
	if !ok {
		if explain {
			if _, _, miss := a.lookup(a.Prefix+"/"+model, thinking, forcePrefix, catalog, false); miss.Reason != "" {
				return Name{}, Via{}, Miss{Reason: MissNotOffered}
			}
		}
		return Name{}, Via{}, Miss{Reason: MissPrefix, Rule: a.Prefix}
	}
	var via Via
	if name != model {
		via.Prefix = a.Prefix
	}
	if len(a.Models) > 0 || catalog != nil {
		if found := named(a.baseNames(catalog), name, thinking); len(found) > 0 {
			if n := found[0]; n.Base != n.Public {
				via.Alias = n.Base
			}
			return found[0], via, Miss{}
		}
		if !explain {
			return Name{}, via, Miss{Reason: MissNotOffered}
		}
		return Name{}, via, a.listedMiss(name, catalog)
	}
	via.Unlisted = true
	if r, ok := a.aliasNamed(name, thinking); ok {
		if p := a.excludedBy(r.Name); p != "" {
			return Name{}, via, Miss{Reason: MissExcluded, Rule: p}
		}
		via.Alias = r.Name
		return Name{Public: r.Alias, Upstream: r.Name, forceMapped: r.ForceMapping}, via, Miss{}
	}
	for _, r := range a.aliasesOf(name) {
		if !r.Fork {
			return Name{}, via, Miss{Reason: MissAlias, Rule: r.Alias}
		}
	}
	if p := a.excludedBy(name); p != "" {
		return Name{}, via, Miss{Reason: MissExcluded, Rule: p}
	}
	return Name{Public: name, Upstream: name}, via, Miss{}
}

func (a *Account) listedMiss(name string, catalog []string) Miss {
	var base []Name
	if len(a.Models) > 0 {
		for _, m := range a.Models {
			base = append(base, Name{Public: m.public(), Upstream: m.Name})
		}
	} else {
		for _, id := range catalog {
			base = append(base, Name{Public: id, Upstream: id})
		}
	}
	for _, n := range base {
		switch {
		case SameModel(n.Public, name):
			if p := a.excludedBy(n.Public); p != "" {
				return Miss{Reason: MissExcluded, Rule: p}
			}
			for _, r := range a.aliasesOf(n.Public) {
				if !r.Fork {
					return Miss{Reason: MissAlias, Rule: r.Alias}
				}
			}
		case SameModel(n.Upstream, name):
			return Miss{Reason: MissAlias, Rule: n.Public}
		}
		for _, r := range a.aliasesOf(n.Public) {
			if !SameModel(r.Alias, name) {
				continue
			}
			if p := a.excludedBy(n.Public); p != "" {
				return Miss{Reason: MissExcluded, Rule: p}
			}
		}
	}
	return Miss{Reason: MissNotOffered}
}

func (a *Account) unprefixedName(model string, forcePrefix bool) (string, bool) {
	if a.Prefix == "" {
		return model, true
	}
	if head, rest, ok := strings.Cut(model, "/"); ok && rest != "" && SameModel(head, a.Prefix) {
		return rest, true
	}
	return model, !forcePrefix || SameModel(model, a.Prefix)
}

func (a *Account) aliasesOf(name string) []ModelAlias {
	var out []ModelAlias
	for _, r := range a.ModelAlias {
		if SameModel(r.Name, name) && !SameModel(r.Alias, name) {
			out = append(out, r)
		}
	}
	return out
}

func (a *Account) aliasNamed(name, thinking string) (ModelAlias, bool) {
	for _, suffix := range spellings(thinking) {
		for _, r := range a.ModelAlias {
			if nameIs(r.Alias, name, suffix) && !SameModel(r.Name, r.Alias) {
				return r, true
			}
		}
	}
	return ModelAlias{}, false
}

func (a *Account) excluded(name string) bool { return a.excludedBy(name) != "" }

func (a *Account) excludedBy(name string) string {
	name = modelKey(name)
	for _, p := range a.ExcludedModels {
		if matchPattern(modelKey(strings.TrimSpace(p)), name) {
			return p
		}
	}
	return ""
}

func matchPattern(pattern, s string) bool {
	if pattern == "" {
		return false
	}
	parts := strings.Split(pattern, "*")
	if len(parts) == 1 {
		return pattern == s
	}
	first, last := parts[0], parts[len(parts)-1]
	if !strings.HasPrefix(s, first) {
		return false
	}
	s = s[len(first):]
	if !strings.HasSuffix(s, last) {
		return false
	}
	s = s[:len(s)-len(last)]
	for _, mid := range parts[1 : len(parts)-1] {
		i := strings.Index(s, mid)
		if i < 0 {
			return false
		}
		s = s[i+len(mid):]
	}
	return true
}

func (n Name) listedDisplayName() string {
	if n.alias != "" && n.alias != n.Upstream {
		return n.alias
	}
	return n.Upstream
}
