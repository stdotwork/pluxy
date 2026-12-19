package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"
)

func randomJSONSchema(r *rand.Rand, depth int, defs *[]string) map[string]any {
	s := map[string]any{}
	pick := func(options ...any) any { return options[r.IntN(len(options))] }
	maybe := func(n int) bool { return r.IntN(n) == 0 }
	if maybe(3) {
		s["description"] = "d"
	}
	if maybe(6) {
		s["title"] = "T"
	}
	if maybe(8) {
		s["x-vendor"] = true
	}
	if maybe(10) {
		s["$comment"] = "c"
	}
	if depth > 0 && len(*defs) > 0 && maybe(6) {
		return map[string]any{"$ref": "#/$defs/" + (*defs)[r.IntN(len(*defs))]}
	}
	kind := r.IntN(8)
	if depth <= 0 {
		kind %= 4
	}
	switch kind {
	case 0:
		s["type"] = pick("string", []any{"string", "null"})
		if maybe(2) {
			s["minLength"] = json.Number("1")
		}
		if maybe(3) {
			s["pattern"] = "^a"
			s["format"] = "email"
		}
		if maybe(3) {
			s["enum"] = []any{"a", "b"}
		}
		if maybe(5) {
			s["const"] = "a"
		}
	case 1:
		s["type"] = pick("integer", "number", []any{"integer", "string"})
		if maybe(2) {
			s["minimum"] = json.Number("0")
			s["exclusiveMaximum"] = json.Number("10")
			s["multipleOf"] = json.Number("2")
		}
	case 2:
		s["type"] = "boolean"
		if maybe(3) {
			s["enum"] = []any{true}
		}
	case 3:
		s["type"] = "null"
	case 4:
		s["type"] = "array"
		s["items"] = randomJSONSchema(r, depth-1, defs)
		if maybe(3) {
			s["uniqueItems"] = true
			s["maxItems"] = json.Number("3")
		}
	case 5, 6:
		s["type"] = "object"
		props := map[string]any{}
		var required []any
		for i := range r.IntN(4) {
			name := fmt.Sprint("p", i)
			props[name] = randomJSONSchema(r, depth-1, defs)
			if maybe(2) {
				required = append(required, name)
			}
		}
		s["properties"] = props
		if len(required) > 0 {
			s["required"] = required
		}
		switch r.IntN(5) {
		case 0:
			s["additionalProperties"] = false
		case 1:
			s["additionalProperties"] = randomJSONSchema(r, depth-1, defs)
		}
		if maybe(5) {
			s["patternProperties"] = map[string]any{"^x": map[string]any{"type": "string"}}
		}
		if maybe(5) {
			s["if"] = map[string]any{"properties": map[string]any{"p0": map[string]any{"const": "a"}}}
			s["then"] = map[string]any{"properties": map[string]any{"q": map[string]any{"type": "string"}}}
			s["else"] = map[string]any{"properties": map[string]any{"q2": map[string]any{"type": "integer"}}}
		}
		if maybe(5) {
			s["allOf"] = []any{map[string]any{"required": []any{"p0"}}, map[string]any{"properties": map[string]any{"r": map[string]any{"type": "string"}}}}
		}
		if maybe(6) {
			s["not"] = map[string]any{"type": "null"}
		}
	case 7:
		key := pick("anyOf", "oneOf").(string)
		branches := []any{randomJSONSchema(r, depth-1, defs)}
		if maybe(2) {
			branches = append(branches, map[string]any{"type": "null"})
		}
		if maybe(2) {
			branches = append(branches, randomJSONSchema(r, depth-1, defs))
		}
		s[key] = branches
	}
	return s
}

var unsupportedSchemaKeywords = []string{
	"$schema", "$defs", "definitions", "$id", "id", "$anchor", "$vocabulary", "$dynamicRef", "$dynamicAnchor", "$comment",
	"$ref", "propertyNames", "patternProperties", "dependentRequired", "dependentSchemas", "dependencies", "not",
	"unevaluatedProperties", "unevaluatedItems", "additionalItems", "contentSchema", "contentMediaType", "contentEncoding",
	"readOnly", "writeOnly", "deprecated", "discriminator", "enumDescriptions", "enumTitles", "prefill", "encrypted",
}

var hintedSchemaConstraints = []string{
	"minLength", "maxLength", "exclusiveMinimum", "exclusiveMaximum", "pattern", "minItems", "maxItems",
	"uniqueItems", "contains", "format", "default", "examples", "minimum", "maximum", "multipleOf",
}

func schemaLevelKeys(v any, visit func(key string, node map[string]any)) {
	switch s := v.(type) {
	case []any:
		for _, item := range s {
			schemaLevelKeys(item, visit)
		}
	case map[string]any:
		for k := range s {
			visit(k, s)
		}
		if props, ok := s["properties"].(map[string]any); ok {
			for _, sub := range props {
				schemaLevelKeys(sub, visit)
			}
		}
		for _, k := range []string{"items", "prefixItems", "anyOf", "oneOf", "allOf", "additionalProperties", "then", "else", "if"} {
			schemaLevelKeys(s[k], visit)
		}
	}
}

func TestCleanSchemaLeavesNoUnsupportedKeywordInAnyMode(t *testing.T) {
	r := rand.New(rand.NewPCG(31, 32))
	modes := []schemaMode{{}, {response: true}, {claude: true}, {keepTitle: true}, {claude: true, keepTitle: true}, {response: true, keepTitle: true}}
	for range 1200 {
		var names []string
		defs := map[string]any{}
		for i := range r.IntN(3) {
			name := fmt.Sprint("d", i)
			defs[name] = randomJSONSchema(r, 1, &names)
			names = append(names, name)
		}
		root := randomJSONSchema(r, 3, &names)
		root["type"] = "object"
		if _, ok := root["properties"]; !ok {
			root["properties"] = map[string]any{"a": randomJSONSchema(r, 2, &names)}
		}
		if len(defs) > 0 {
			root["$defs"] = defs
		}
		in, err := json.Marshal(root)
		if err != nil {
			t.Fatal(err)
		}
		for _, mode := range modes {
			out := cleanSchema(in, mode)
			var cleaned any
			if err := json.Unmarshal(out, &cleaned); err != nil {
				t.Fatalf("%+v: output is not JSON: %v\n%s", mode, err, out)
			}
			schemaLevelKeys(cleaned, func(k string, node map[string]any) {
				bad := slices.Contains(unsupportedSchemaKeywords, k) || slices.Contains(hintedSchemaConstraints, k) ||
					k == "const" || k == "if" || k == "then" || k == "else" || k == "allOf" || k == "$ref" ||
					k == "title" && !mode.keepTitle || !mode.response && (k == "enum" || k == "additionalProperties")
				if bad {
					t.Fatalf("%+v: %q is still in\n%s\nfrom\n%s", mode, k, out, in)
				}
				if k == "type" {
					if _, ok := node["type"].(string); !ok {
						t.Fatalf("%+v: type %v is not one type name in\n%s", mode, node["type"], out)
					}
				}
				if mode.claude && (k == "anyOf" || k == "oneOf") {
					for _, b := range node[k].([]any) {
						if m, ok := b.(map[string]any); !ok || m["type"] != "null" {
							t.Fatalf("%+v: a union with a branch that is not null is still in\n%s", mode, out)
						}
					}
				}
			})
			if mode.response && bytes.Contains(out, []byte(`"enum"`)) {
				continue
			}
			if again := cleanSchema(out, mode); !bytes.Equal(again, out) {
				t.Fatalf("%+v: cleaning the cleaned schema changed it again:\n%s\n%s", mode, out, again)
			}
		}
	}
}

func TestCleanSchemaTwiceRepeatsAnEnumHintOfAResponseSchema(t *testing.T) {
	in := json.RawMessage(`{"description":"d","anyOf":[{"type":"string","enum":["a","b"],"minLength":1}]}`)
	mode := schemaMode{response: true}
	once := cleanSchema(in, mode)
	if twice := cleanSchema(once, mode); bytes.Equal(twice, once) {
		t.Fatalf("cleaning a cleaned response schema no longer repeats its enum hint: take the response-mode skip out of TestCleanSchemaLeavesNoUnsupportedKeywordInAnyMode")
	}
}
