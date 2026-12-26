// Package toolargs makes the arguments a model wrote for a tool fit the schema the client gave for it,
// where what the model meant is certain. Everything else goes to the client as it came.
package toolargs

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
)

type kinds uint8

const (
	null kinds = 1 << iota
	boolean
	integer
	number
	text
	object
	array

	anything = null | boolean | integer | number | text | object | array
)

var kindNames = map[string]kinds{
	"null": null, "boolean": boolean, "integer": integer, "number": number | integer,
	"string": text, "object": object, "array": array,
}

const maxRefs = 16

type Schema struct {
	root map[string]any
	node any
}

type shape struct {
	kinds    kinds
	enum     []string
	props    map[string]any
	required []string
	closed   bool
	items    any
}

func Parse(raw json.RawMessage) *Schema {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var root map[string]any
	if dec.Decode(&root) != nil || root == nil {
		return nil
	}
	return &Schema{root: root, node: root}
}

func (s *Schema) child(node any) *Schema { return &Schema{root: s.root, node: node} }

func (s *Schema) shape() shape { return s.shapeOf(s.node, 0) }

func (s *Schema) shapeOf(node any, refs int) shape {
	m, ok := node.(map[string]any)
	if !ok || refs > maxRefs {
		return shape{kinds: anything}
	}
	if ref, ok := m["$ref"].(string); ok {
		return s.shapeOf(s.resolve(ref), refs+1)
	}
	out := shape{kinds: kindsOf(m["type"])}
	out.props, _ = m["properties"].(map[string]any)
	out.items = m["items"]
	if list, ok := m["required"].([]any); ok {
		for _, r := range list {
			if name, ok := r.(string); ok {
				out.required = append(out.required, name)
			}
		}
	}
	_, patterns := m["patternProperties"]
	out.closed = m["additionalProperties"] == false && !patterns
	values, _ := m["enum"].([]any)
	if c, ok := m["const"]; ok {
		values = []any{c}
	}
	enumKinds := kinds(0)
	for _, v := range values {
		switch x := v.(type) {
		case string:
			out.enum = append(out.enum, x)
			enumKinds |= text
		case nil:
			enumKinds |= null
		case bool:
			enumKinds |= boolean
		default:
			enumKinds |= number | integer
		}
	}
	if out.kinds == 0 {
		switch {
		case len(values) > 0:
			out.kinds = enumKinds
		case out.props != nil:
			out.kinds = object
		case out.items != nil:
			out.kinds = array
		default:
			return s.combined(m, refs)
		}
	}
	if m["nullable"] == true {
		out.kinds |= null
	}
	if m["allOf"] != nil || m["if"] != nil {
		out.closed = false
	}
	return out
}

func (s *Schema) combined(m map[string]any, refs int) shape {
	open := shape{kinds: anything}
	if all, ok := m["allOf"].([]any); ok {
		if len(all) == 1 {
			return s.shapeOf(all[0], refs+1)
		}
		return open
	}
	branches, ok := m["anyOf"].([]any)
	if !ok {
		branches, ok = m["oneOf"].([]any)
	}
	if !ok || len(branches) == 0 {
		return open
	}
	var out shape
	var objects, arrays, texts, listed int
	for _, b := range branches {
		sh := s.shapeOf(b, refs+1)
		out.kinds |= sh.kinds
		if sh.kinds&object != 0 {
			objects++
			out.props, out.required, out.closed = sh.props, sh.required, sh.closed
		}
		if sh.kinds&array != 0 {
			arrays++
			out.items = sh.items
		}
		if sh.kinds&text != 0 {
			texts++
			if len(sh.enum) > 0 {
				listed++
				out.enum = append(out.enum, sh.enum...)
			}
		}
	}
	if objects != 1 {
		out.props, out.required, out.closed = nil, nil, false
	}
	if arrays != 1 {
		out.items = nil
	}
	if texts != listed {
		out.enum = nil
	}
	if m["nullable"] == true {
		out.kinds |= null
	}
	return out
}

func kindsOf(v any) kinds {
	switch t := v.(type) {
	case string:
		return kindNames[strings.ToLower(t)]
	case []any:
		var out kinds
		for _, one := range t {
			name, _ := one.(string)
			out |= kindNames[strings.ToLower(name)]
		}
		return out
	}
	return 0
}

func (s *Schema) resolve(ref string) any {
	path, ok := strings.CutPrefix(ref, "#")
	if !ok {
		return nil
	}
	var at any = s.root
	for _, step := range strings.Split(strings.TrimPrefix(path, "/"), "/") {
		if step == "" {
			continue
		}
		m, ok := at.(map[string]any)
		if !ok {
			return nil
		}
		at = m[strings.NewReplacer("~1", "/", "~0", "~").Replace(step)]
	}
	return at
}

func (sh shape) needs(name string) bool { return slices.Contains(sh.required, name) }

func (sh shape) declares(name string) bool { _, ok := sh.props[name]; return ok }
