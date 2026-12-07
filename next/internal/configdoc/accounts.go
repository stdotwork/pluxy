package configdoc

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

var ErrNoAccount = errors.New("the config file holds no account with this ID")

func (d *Doc) account(id string) (*yaml.Node, error) {
	var found []*yaml.Node
	collect := func(list *yaml.Node) {
		if list == nil || list.Kind != yaml.SequenceNode {
			return
		}
		for _, a := range list.Content {
			if n := child(a, "id"); n != nil && n.Kind == yaml.ScalarNode && n.Value == id {
				found = append(found, a)
			}
		}
	}
	collect(d.Get("extension", "accounts"))
	if exts := d.Get("extensions"); exts != nil && exts.Kind == yaml.MappingNode {
		for i := 1; i < len(exts.Content); i += 2 {
			collect(child(exts.Content[i], "accounts"))
		}
	}
	switch len(found) {
	case 0:
		return nil, fmt.Errorf("%w: %q", ErrNoAccount, id)
	case 1:
		return found[0], nil
	default:
		return nil, fmt.Errorf("%w: the config file holds %d accounts with the ID %q", ErrInvalid, len(found), id)
	}
}

func (d *Doc) SetAccount(id string, fields map[string]json.RawMessage) error {
	if d.YAML {
		return fmt.Errorf("%w: pluxy runs on a config.yaml, whose accounts are CLIProxyAPI's key entries; change this account in config.yaml", ErrYAMLConflict)
	}
	acct, err := d.account(id)
	if err != nil {
		return err
	}
	for name, raw := range fields {
		if name == "id" {
			return fmt.Errorf("%w: an account's id is not changed here", ErrInvalid)
		}
		if raw != nil && !json.Valid(raw) {
			return fmt.Errorf("%w: %s is not a JSON value", ErrInvalid, name)
		}
	}
	if !d.edited {
		if out, ok := d.spliceAccount(acct, fields); ok {
			if written, err := Parse(out, false); err == nil && written.holdsEdit(d, id, fields) {
				*d = *written
				return nil
			}
		}
	}
	return d.setAccountNodes(acct, fields)
}

func (d *Doc) setAccountNodes(acct *yaml.Node, fields map[string]json.RawMessage) error {
	for _, name := range slices.Sorted(maps.Keys(fields)) {
		raw := fields[name]
		if raw == nil {
			deleteKey(acct, name)
			continue
		}
		n, err := jsonNode(raw)
		if err != nil {
			return fmt.Errorf("%w: %s: %v", ErrInvalid, name, err)
		}
		if cur := child(acct, name); cur != nil {
			*cur = *n
		} else {
			acct.Content = append(acct.Content, String(name), n)
		}
	}
	d.edited = true
	return nil
}

func deleteKey(m *yaml.Node, key string) {
	for i := len(m.Content) - 2; i >= 0; i -= 2 {
		if keyName(m.Content[i]) == key {
			m.Content = slices.Delete(m.Content, i, i+2)
		}
	}
}

func jsonNode(raw json.RawMessage) (*yaml.Node, error) {
	n, _, err := parseJSON(raw)
	return n, err
}

func (written *Doc) holdsEdit(before *Doc, id string, fields map[string]json.RawMessage) bool {
	want, err := decodeDoc(before.src)
	if err != nil {
		return false
	}
	acct := accountIn(want, id)
	if acct == nil {
		return false
	}
	for name, raw := range fields {
		if raw == nil {
			delete(acct, name)
			continue
		}
		v, err := decodeDoc(raw)
		if err != nil {
			return false
		}
		acct[name] = v
	}
	got, err := decodeDoc(written.src)
	return err == nil && reflect.DeepEqual(got, want)
}

func decodeDoc(b []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var v any
	err := dec.Decode(&v)
	return v, err
}

func accountIn(doc any, id string) map[string]any {
	root, _ := doc.(map[string]any)
	var lists []any
	if ext, ok := root["extension"].(map[string]any); ok {
		lists = append(lists, ext["accounts"])
	}
	if exts, ok := root["extensions"].(map[string]any); ok {
		for _, x := range exts {
			if ext, ok := x.(map[string]any); ok {
				lists = append(lists, ext["accounts"])
			}
		}
	}
	for _, l := range lists {
		list, _ := l.([]any)
		for _, a := range list {
			if m, ok := a.(map[string]any); ok && m["id"] == id {
				return m
			}
		}
	}
	return nil
}

type splice struct {
	span
	text string
}

func (d *Doc) spliceAccount(acct *yaml.Node, fields map[string]json.RawMessage) ([]byte, bool) {
	whole, ok := d.spans[acct]
	if !ok || len(acct.Content) == 0 {
		return nil, false
	}
	lastKey, ok := d.spans[acct.Content[len(acct.Content)-2]]
	if !ok {
		return nil, false
	}
	lineStart := bytes.LastIndexByte(d.src[:lastKey.start], '\n') + 1
	lead := d.src[lineStart:lastKey.start]
	multiline := len(bytes.TrimLeft(lead, " \t")) == 0 && lineStart > whole.start
	indent := string(lead)
	unit := jsonIndent(d.src)
	render := func(raw json.RawMessage) (string, bool) {
		var buf bytes.Buffer
		if err := json.Compact(&buf, raw); err != nil {
			return "", false
		}
		if !multiline || unit == "" {
			return buf.String(), true
		}
		var out bytes.Buffer
		if err := json.Indent(&out, buf.Bytes(), indent, unit); err != nil {
			return "", false
		}
		return out.String(), true
	}
	var edits []splice
	var added []string
	gone := map[int]bool{}
	for _, name := range slices.Sorted(maps.Keys(fields)) {
		raw := fields[name]
		pairs := keyPairs(acct, name)
		if raw == nil {
			for _, i := range pairs {
				gone[i] = true
			}
			continue
		}
		text, ok := render(raw)
		if !ok {
			return nil, false
		}
		if len(pairs) == 0 {
			if multiline {
				added = append(added, ",\n"+indent+jsonString(name)+": "+text)
			} else {
				added = append(added, ", "+jsonString(name)+": "+text)
			}
			continue
		}
		v, ok := d.spans[acct.Content[pairs[len(pairs)-1]+1]]
		if !ok {
			return nil, false
		}
		edits = append(edits, splice{v, text})
	}
	cut, lastKept, ok := d.cutMembers(acct, gone)
	if !ok {
		return nil, false
	}
	edits = append(edits, cut...)
	if len(added) > 0 {
		end, ok := d.spans[acct.Content[lastKept+1]]
		if !ok {
			return nil, false
		}
		edits = append(edits, splice{span{end.end, end.end}, strings.Join(added, "")})
	}
	return d.spliced(edits)
}

func keyPairs(m *yaml.Node, key string) []int {
	var at []int
	for i := 0; i+1 < len(m.Content); i += 2 {
		if keyName(m.Content[i]) == key {
			at = append(at, i)
		}
	}
	return at
}

func (d *Doc) cutMembers(m *yaml.Node, gone map[int]bool) ([]splice, int, bool) {
	lastKept := -1
	for i := 0; i+1 < len(m.Content); i += 2 {
		if !gone[i] {
			lastKept = i
		}
	}
	if lastKept < 0 {
		return nil, 0, false
	}
	var cut []splice
	for i := 0; i+1 < len(m.Content); i += 2 {
		if !gone[i] {
			continue
		}
		first := i
		for i+2 < len(m.Content) && gone[i+2] {
			i += 2
		}
		var s span
		var ok bool
		if i+2 < len(m.Content) {
			s, ok = d.between(m.Content[first], m.Content[i+2], true)
		} else {
			s, ok = d.between(m.Content[lastKept+1], m.Content[i+1], false)
		}
		if !ok {
			return nil, 0, false
		}
		cut = append(cut, splice{s, ""})
	}
	return cut, lastKept, true
}

func (d *Doc) between(from, to *yaml.Node, fromStart bool) (span, bool) {
	a, ok := d.spans[from]
	b, ok2 := d.spans[to]
	if !ok || !ok2 {
		return span{}, false
	}
	if fromStart {
		return span{a.start, b.start}, true
	}
	return span{a.end, b.end}, true
}

func (d *Doc) spliced(edits []splice) ([]byte, bool) {
	slices.SortStableFunc(edits, func(a, b splice) int {
		if a.start != b.start {
			return a.start - b.start
		}
		return a.end - b.end
	})
	var out bytes.Buffer
	out.Grow(len(d.src))
	last := 0
	for _, e := range edits {
		if e.start < last {
			return nil, false
		}
		out.Write(d.src[last:e.start])
		out.WriteString(e.text)
		last = e.end
	}
	out.Write(d.src[last:])
	return out.Bytes(), true
}
