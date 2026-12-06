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
		if o, ok := origins[n.Public]; ok && (o != origin || servesUnder(out, n)) {
			return
		}
		origins[n.Public] = origin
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
		if !forcePrefix || n.Public == a.Prefix {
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

func nameIs(configured, model, thinking string) bool {
	if thinking == "" {
		return configured == model
	}
	base, suffix := llm.SplitThinkingSuffix(configured)
	return suffix == thinking && base == model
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
	for _, name := range a.unprefixed(model, forcePrefix) {
		if len(a.Models) > 0 || len(catalog) > 0 {
			if found := named(a.baseNames(catalog), name, thinking); len(found) > 0 {
				return found[0], true
			}
			continue
		}
		if r, ok := a.aliasNamed(name, thinking); ok {
			if !a.excluded(r.Name) {
				return Name{Public: r.Alias, Upstream: r.Name, forceMapped: r.ForceMapping}, true
			}
			continue
		}
		hidden := false
		for _, r := range a.aliasesOf(name) {
			hidden = hidden || !r.Fork
		}
		if !hidden && !a.excluded(name) {
			return Name{Public: name, Upstream: name}, true
		}
	}
	return Name{}, false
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

func (a *Account) unprefixed(model string, forcePrefix bool) []string {
	if a.Prefix == "" {
		return []string{model}
	}
	if rest, ok := strings.CutPrefix(model, a.Prefix+"/"); ok && rest != "" {
		return []string{rest}
	}
	if !forcePrefix || model == a.Prefix {
		return []string{model}
	}
	return nil
}

func (a *Account) aliasesOf(name string) []ModelAlias {
	var out []ModelAlias
	for _, r := range a.ModelAlias {
		if strings.EqualFold(r.Name, name) && !strings.EqualFold(r.Alias, name) {
			out = append(out, r)
		}
	}
	return out
}

func (a *Account) aliasNamed(name, thinking string) (ModelAlias, bool) {
	for _, suffix := range spellings(thinking) {
		for _, r := range a.ModelAlias {
			if nameIs(r.Alias, name, suffix) && !strings.EqualFold(r.Name, r.Alias) {
				return r, true
			}
		}
	}
	return ModelAlias{}, false
}

func (a *Account) excluded(name string) bool {
	name = strings.ToLower(name)
	for _, p := range a.ExcludedModels {
		if matchPattern(strings.ToLower(strings.TrimSpace(p)), name) {
			return true
		}
	}
	return false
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
