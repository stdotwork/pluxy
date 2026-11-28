package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
)

// Cloud Code takes schemas in the OpenAPI subset Gemini's parameters field reads, not full JSON
// Schema:
//
//   - constraints Cloud Code does not take (minLength, pattern, minimum, ...);
//   - if, then and else, which it lacks too;
//   - allOf, which Cloud Code's schema lacks;
//   - Google's Schema type has a title field;
//   - a function's parameters lose their enums (Cloud Code does not enforce them) and
//     additionalProperties; a response schema keeps both, as Cloud Code enforces them there, but
//     loses a boolean's enum;
//   - for Claude models, whose backend rejects unions in function declarations;
//   - Claude's VALIDATED mode wants a required property in every object.

type schemaMode struct {
	response     bool
	claude       bool
	keepTitle    bool
	placeholders bool
}

const placeholderReason = "Brief explanation of why you are calling this tool"

type placeholderStep struct {
	key string
	any bool
}

type placeholderSite struct {
	path []placeholderStep
	name string
}

type placeholders map[string][]placeholderSite

var hintedConstraints = []string{
	"minLength", "maxLength", "exclusiveMinimum", "exclusiveMaximum", "pattern", "minItems", "maxItems",
	"uniqueItems", "contains", "format", "default", "examples", "minimum", "maximum", "multipleOf",
}

var removedKeywords = []string{
	"$schema", "$defs", "definitions", "$id", "id", "$anchor", "$vocabulary", "$dynamicRef", "$dynamicAnchor", "$comment",
	"propertyNames", "patternProperties", "dependentRequired", "dependentSchemas", "dependencies",
	"not", "unevaluatedProperties", "unevaluatedItems", "additionalItems", "contentSchema",
	"contentMediaType", "contentEncoding", "readOnly", "writeOnly", "deprecated", "discriminator",
	"enumDescriptions", "enumTitles", "prefill", "encrypted",
}

const maxRefDepth = 16

func cleanTools(raw json.RawMessage, claude, group bool) (json.RawMessage, placeholders) {
	var tools []map[string]json.RawMessage
	if json.Unmarshal(raw, &tools) != nil {
		return raw, nil
	}
	var added placeholders
	declared := map[string]declaredNames{}
	for _, t := range tools {
		for _, key := range []string{"functionDeclarations", "function_declarations"} {
			var decls []map[string]json.RawMessage
			if json.Unmarshal(t[key], &decls) != nil {
				continue
			}
			for _, d := range decls {
				if js, ok := d["parametersJsonSchema"]; ok {
					if _, has := d["parameters"]; !has {
						d["parameters"] = js
					}
					delete(d, "parametersJsonSchema")
				}
				if p, ok := d["parameters"]; ok {
					cleaned, sites, names := cleanParameters(p, schemaMode{claude: claude, keepTitle: group, placeholders: group})
					d["parameters"] = cleaned
					var name string
					_ = json.Unmarshal(d["name"], &name)
					if declared[name] == nil {
						declared[name] = declaredNames{}
					}
					declared[name].merge(names)
					if len(sites) > 0 {
						if added == nil {
							added = placeholders{}
						}
						added[name] = append(added[name], sites...)
					}
				}
				for _, rk := range []string{"responseJsonSchema", "response_json_schema"} {
					if r, ok := d[rk]; ok {
						if _, has := d["response"]; !has {
							d["response"] = r
						}
						delete(d, rk)
					}
				}
				if r, ok := d["response"]; ok {
					d["response"] = cleanSchema(r, schemaMode{response: true, keepTitle: group})
				}
			}
			t[key], _ = json.Marshal(decls)
		}
	}
	out, err := json.Marshal(tools)
	if err != nil {
		return raw, nil
	}
	for name, sites := range added {
		kept := slices.DeleteFunc(sites, func(s placeholderSite) bool { return declared[name][pathKey(s.path)][s.name] })
		if len(kept) == 0 {
			delete(added, name)
		} else {
			added[name] = kept
		}
	}
	return out, added
}

func cleanResponseSchema(gen map[string]json.RawMessage) bool {
	changed := false
	for _, k := range []string{"responseJsonSchema", "response_json_schema", "response_schema"} {
		if v, ok := gen[k]; ok {
			if _, has := gen["responseSchema"]; !has {
				gen["responseSchema"] = v
			}
			delete(gen, k)
			changed = true
		}
	}
	if v, ok := gen["responseSchema"]; ok {
		gen["responseSchema"] = cleanSchema(v, schemaMode{response: true, keepTitle: true})
		changed = true
	}
	return changed
}

func cleanSchema(raw json.RawMessage, mode schemaMode) json.RawMessage {
	out, _, _ := cleanParameters(raw, mode)
	return out
}

func cleanParameters(raw json.RawMessage, mode schemaMode) (json.RawMessage, []placeholderSite, declaredNames) {
	var root any
	if json.Unmarshal(raw, &root) != nil {
		return raw, nil, nil
	}
	defs := map[string]any{}
	if m, ok := root.(map[string]any); ok {
		for _, k := range []string{"$defs", "definitions"} {
			if d, ok := m[k].(map[string]any); ok {
				for name, v := range d {
					defs["#/"+k+"/"+name] = v
				}
			}
		}
	}
	cleaned := cleanTree(root, defs, mode)
	typeObjects(cleaned)
	var sites []placeholderSite
	declared := declaredNames{}
	if mode.placeholders && !mode.response {
		whole := cleaned
		if mode.claude {
			whole = cleanTree(root, defs, schemaMode{keepTitle: mode.keepTitle})
		}
		collectDeclared(whole, nil, declared)
		addPlaceholders(cleaned, nil, &sites)
	}
	out, err := json.Marshal(cleaned)
	if err != nil {
		return raw, nil, nil
	}
	return out, sites, declared
}

func typeObjects(node any) {
	m, ok := node.(map[string]any)
	if !ok {
		return
	}
	schemaChildren(m, nil, func(child any, _ []placeholderStep) { typeObjects(child) })
	if _, typed := m["type"]; typed {
		return
	}
	if _, ok := m["properties"].(map[string]any); ok {
		m["type"] = "object"
	}
}

func pathKey(path []placeholderStep) string {
	parts := make([]string, len(path))
	for i, st := range path {
		if st.any {
			parts[i] = "*"
		} else {
			parts[i] = strconv.Quote(st.key)
		}
	}
	return strings.Join(parts, "/")
}

type declaredNames map[string]map[string]bool

func (d declaredNames) merge(other declaredNames) {
	for k, names := range other {
		if d[k] == nil {
			d[k] = map[string]bool{}
		}
		for n := range names {
			d[k][n] = true
		}
	}
}

func schemaChildren(m map[string]any, path []placeholderStep, fn func(child any, path []placeholderStep)) {
	step := func(s placeholderStep) []placeholderStep { return append(slices.Clone(path), s) }
	if props, ok := m["properties"].(map[string]any); ok {
		for _, name := range slices.Sorted(maps.Keys(props)) {
			fn(props[name], step(placeholderStep{key: name}))
		}
	}
	for _, k := range []string{"items", "prefixItems"} {
		switch items := m[k].(type) {
		case map[string]any:
			fn(items, step(placeholderStep{any: true}))
		case []any:
			for _, it := range items {
				fn(it, step(placeholderStep{any: true}))
			}
		}
	}
	for _, k := range []string{"anyOf", "oneOf"} {
		if branches, ok := m[k].([]any); ok {
			for _, b := range branches {
				fn(b, path)
			}
		}
	}
}

func collectDeclared(node any, path []placeholderStep, declared declaredNames) {
	m, ok := node.(map[string]any)
	if !ok {
		return
	}
	key := pathKey(path)
	note := func(name string) {
		if declared[key] == nil {
			declared[key] = map[string]bool{}
		}
		declared[key][name] = true
	}
	if props, ok := m["properties"].(map[string]any); ok {
		for name := range props {
			note(name)
		}
	}
	if list, ok := m["required"].([]any); ok {
		for _, r := range list {
			if name, ok := r.(string); ok {
				note(name)
			}
		}
	}
	schemaChildren(m, path, func(child any, p []placeholderStep) { collectDeclared(child, p, declared) })
}

func addPlaceholders(node any, path []placeholderStep, sites *[]placeholderSite) {
	m, ok := node.(map[string]any)
	if !ok {
		return
	}
	schemaChildren(m, path, func(child any, p []placeholderStep) { addPlaceholders(child, p, sites) })
	if _, ok := m["anyOf"].([]any); ok {
		return
	}
	if _, ok := m["oneOf"].([]any); ok {
		return
	}
	own, hasOwn := m["properties"]
	props, isMap := own.(map[string]any)
	if hasOwn && !isMap {
		return
	}
	if m["type"] != "object" {
		return
	}
	if props == nil {
		props = map[string]any{}
	}
	switch {
	case len(props) == 0:
		props["reason"] = map[string]any{"type": "string", "description": placeholderReason}
		m["required"] = []any{"reason"}
		*sites = append(*sites, placeholderSite{path: path, name: "reason"})
	default:
		if list, ok := m["required"].([]any); ok {
			for _, r := range list {
				if name, ok := r.(string); ok {
					if _, declared := props[name]; declared {
						return
					}
				}
			}
		}
		if _, has := props["_"]; !has {
			props["_"] = map[string]any{"type": "boolean"}
			*sites = append(*sites, placeholderSite{path: path, name: "_"})
		}
		m["required"] = []any{"_"}
	}
	if !hasOwn {
		m["properties"] = props
	}
}

func (p placeholders) strip(data []byte) []byte {
	if len(p) == 0 || !bytes.Contains(data, []byte(`"functionCall"`)) {
		return data
	}
	var chunk map[string]json.RawMessage
	if json.Unmarshal(data, &chunk) != nil {
		return data
	}
	var cands []map[string]json.RawMessage
	if json.Unmarshal(chunk["candidates"], &cands) != nil {
		return data
	}
	changed := false
	for _, cand := range cands {
		var content map[string]json.RawMessage
		var parts []map[string]json.RawMessage
		if json.Unmarshal(cand["content"], &content) != nil || json.Unmarshal(content["parts"], &parts) != nil {
			continue
		}
		partsChanged := false
		for _, part := range parts {
			var call map[string]json.RawMessage
			if json.Unmarshal(part["functionCall"], &call) != nil {
				continue
			}
			var name string
			_ = json.Unmarshal(call["name"], &name)
			sites := p[name]
			if len(sites) == 0 || len(call["args"]) == 0 {
				continue
			}
			if args, ok := stripSites(call["args"], sites); ok {
				call["args"] = args
				part["functionCall"], _ = marshalPlain(call)
				partsChanged = true
			}
		}
		if partsChanged {
			content["parts"], _ = marshalPlain(parts)
			cand["content"], _ = marshalPlain(content)
			changed = true
		}
	}
	if !changed {
		return data
	}
	chunk["candidates"], _ = marshalPlain(cands)
	out, err := marshalPlain(chunk)
	if err != nil {
		return data
	}
	return out
}

func stripSites(args json.RawMessage, sites []placeholderSite) (json.RawMessage, bool) {
	dec := json.NewDecoder(bytes.NewReader(args))
	dec.UseNumber()
	var root any
	if dec.Decode(&root) != nil {
		return args, false
	}
	removed := false
	for _, s := range sites {
		targets := []any{root}
		for _, st := range s.path {
			var next []any
			for _, t := range targets {
				switch v := t.(type) {
				case map[string]any:
					if st.any {
						for _, c := range v {
							next = append(next, c)
						}
					} else if c, ok := v[st.key]; ok {
						next = append(next, c)
					}
				case []any:
					if st.any {
						next = append(next, v...)
					}
				}
			}
			targets = next
		}
		for _, t := range targets {
			if m, ok := t.(map[string]any); ok {
				if _, has := m[s.name]; has {
					delete(m, s.name)
					removed = true
				}
			}
		}
	}
	if !removed {
		return args, false
	}
	out, err := marshalPlain(root)
	if err != nil {
		return args, false
	}
	return out, true
}

// marshalPlain is json.Marshal without the escaping of <, > and &, which would change text the
// model wrote in a call's arguments.
func marshalPlain(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

func cleanTree(root any, defs map[string]any, mode schemaMode) any {
	return flatten(mergeAllOf(mergeConditionals(clean(root, defs, mode, 0))), mode)
}

func walkSchema(v any, fn func(map[string]any) any) any {
	switch x := v.(type) {
	case []any:
		for i, val := range x {
			x[i] = walkSchema(val, fn)
		}
		return x
	case map[string]any:
		for k, val := range x {
			if k == "properties" {
				if props, ok := val.(map[string]any); ok {
					for name, p := range props {
						props[name] = walkSchema(p, fn)
					}
				}
				continue
			}
			x[k] = walkSchema(val, fn)
		}
		return fn(x)
	}
	return v
}

func mergeConditionals(v any) any {
	return walkSchema(v, func(m map[string]any) any {
		for _, k := range []string{"then", "else"} {
			branch, _ := m[k].(map[string]any)
			props, _ := branch["properties"].(map[string]any)
			if len(props) == 0 {
				continue
			}
			dest, ok := m["properties"].(map[string]any)
			if !ok {
				if _, has := m["properties"]; has {
					continue
				}
				dest = map[string]any{}
			}
			for name, p := range props {
				if _, has := dest[name]; !has {
					dest[name] = p
				}
			}
			m["properties"] = dest
		}
		delete(m, "if")
		delete(m, "then")
		delete(m, "else")
		return m
	})
}

func mergeAllOf(v any) any {
	return walkSchema(v, func(m map[string]any) any {
		branches, has := m["allOf"]
		if !has {
			return m
		}
		delete(m, "allOf")
		list, _ := branches.([]any)
		for _, b := range list {
			bm, ok := b.(map[string]any)
			if !ok {
				continue
			}
			for _, k := range slices.Sorted(maps.Keys(bm)) {
				switch k {
				case "required":
					names, ok := bm[k].([]any)
					if !ok {
						continue
					}
					req, _ := m["required"].([]any)
					for _, n := range names {
						if !slices.Contains(req, n) {
							req = append(req, n)
						}
					}
					if len(req) > 0 {
						m["required"] = req
					}
				case "allOf":
				default:
					fillMissing(m, k, bm[k])
				}
			}
		}
		return m
	})
}

func fillMissing(m map[string]any, k string, v any) {
	cur, has := m[k]
	if !has {
		m[k] = v
		return
	}
	cm, ok1 := cur.(map[string]any)
	vm, ok2 := v.(map[string]any)
	if !ok1 || !ok2 {
		return
	}
	for kk, vv := range vm {
		fillMissing(cm, kk, vv)
	}
}

func flatten(v any, mode schemaMode) any {
	return walkSchema(v, func(out map[string]any) any {
		for _, uk := range []string{"anyOf", "oneOf"} {
			if branches, ok := out[uk].([]any); ok {
				if sel := flattenUnion(out, branches, mode); sel != nil {
					return sel
				}
			}
		}
		if types, ok := out["type"].([]any); ok {
			var nonNull []string
			null := false
			for _, t := range types {
				if s, _ := t.(string); s == "null" {
					null = true
				} else if s != "" {
					nonNull = append(nonNull, s)
				}
			}
			if len(nonNull) > 0 {
				out["type"] = nonNull[0]
			} else {
				delete(out, "type")
			}
			if len(nonNull) > 1 {
				addHint(out, "Accepts: "+strings.Join(nonNull, " | "))
			}
			if null {
				out["nullable"] = true
				if len(nonNull) <= 1 {
					addHint(out, "(nullable)")
				}
			}
		}
		return out
	})
}

func clean(v any, defs map[string]any, mode schemaMode, depth int) any {
	switch x := v.(type) {
	case []any:
		out := make([]any, len(x))
		for i, val := range x {
			out[i] = clean(val, defs, mode, depth)
		}
		return out
	case map[string]any:
		return cleanObject(x, defs, mode, depth)
	}
	return v
}

func cleanObject(x map[string]any, defs map[string]any, mode schemaMode, depth int) any {
	if ref, ok := x["$ref"].(string); ok {
		target, found := defs[ref]
		if !found || depth >= maxRefDepth {
			return map[string]any{"type": "object"}
		}
		merged := map[string]any{}
		if t, ok := target.(map[string]any); ok {
			for k, val := range t {
				merged[k] = val
			}
		}
		for k, val := range x {
			if k != "$ref" {
				merged[k] = val
			}
		}
		return cleanObject(merged, defs, mode, depth+1)
	}
	out := map[string]any{}
	for k, val := range x {
		switch {
		case k == "properties":
			if props, ok := val.(map[string]any); ok {
				cleaned := map[string]any{}
				for name, p := range props {
					cleaned[name] = clean(p, defs, mode, depth)
				}
				out[k] = cleaned
				continue
			}
			out[k] = val
		case k == "title" && !mode.keepTitle:
		case slices.Contains(removedKeywords, k):
		default:
			out[k] = clean(val, defs, mode, depth)
		}
	}
	if c, ok := out["const"]; ok {
		if _, has := out["enum"]; !has {
			out["enum"] = []any{c}
		}
		delete(out, "const")
	}
	if enum, ok := out["enum"].([]any); ok {
		if len(enum) > 1 && len(enum) <= 10 {
			addHint(out, "Allowed: "+joinValues(enum, ", "))
		}
		if !mode.response || out["type"] == "boolean" {
			if len(enum) == 1 {
				addHint(out, "Allowed: "+valueString(enum[0]))
			}
			delete(out, "enum")
		}
	}
	if ap, ok := out["additionalProperties"]; ok {
		if ap == false && !mode.response {
			addHint(out, "No extra properties allowed")
		}
		if ap != false || !mode.response {
			delete(out, "additionalProperties")
		}
	}
	for _, k := range hintedConstraints {
		if val, ok := out[k]; ok {
			addHint(out, k+": "+valueString(val))
			delete(out, k)
		}
	}
	return out
}

func flattenUnion(parent map[string]any, branches []any, mode schemaMode) map[string]any {
	var nonNull []map[string]any
	null := false
	for _, b := range branches {
		m, _ := b.(map[string]any)
		if m == nil {
			continue
		}
		if m["type"] == "null" {
			null = true
			continue
		}
		nonNull = append(nonNull, m)
	}
	if len(nonNull) == 0 || (len(nonNull) > 1 && !mode.claude) {
		return nil
	}
	best, types := 0, []string{}
	bestScore := -1
	for i, b := range nonNull {
		score, t := branchScore(b)
		if t != "" {
			types = append(types, t)
		}
		if score > bestScore {
			best, bestScore = i, score
		}
	}
	if null {
		types = append(types, "null")
	}
	sel := map[string]any{}
	for k, v := range nonNull[best] {
		sel[k] = v
	}
	if null {
		sel["nullable"] = true
	}
	if d, _ := parent["description"].(string); d != "" {
		if own, _ := sel["description"].(string); own == "" {
			sel["description"] = d
		} else if own != d {
			sel["description"] = d + " (" + own + ")"
		}
	}
	switch {
	case len(types) > 1 && len(nonNull) > 1:
		addHint(sel, "Accepts: "+strings.Join(types, " | "))
	case null:
		addHint(sel, "(nullable)")
	}
	return sel
}

func branchScore(b map[string]any) (int, string) {
	t, _ := b["type"].(string)
	switch {
	case t == "object" || b["properties"] != nil:
		return 3, "object"
	case t == "array" || b["items"] != nil:
		return 2, "array"
	case t != "":
		return 1, t
	}
	return 0, ""
}

func addHint(m map[string]any, hint string) {
	d, _ := m["description"].(string)
	switch {
	case d == "":
		m["description"] = hint
	case d == hint || strings.HasPrefix(d, hint+" (") || strings.Contains(d, "("+hint+")"):
	default:
		m["description"] = fmt.Sprintf("%s (%s)", d, hint)
	}
}

func joinValues(vals []any, sep string) string {
	s := make([]string, len(vals))
	for i, v := range vals {
		s[i] = valueString(v)
	}
	return strings.Join(s, sep)
}

func valueString(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	b, _ := json.Marshal(v)
	return string(b)
}
