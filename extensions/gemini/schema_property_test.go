package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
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

func TestCleanToolSchemaLeavesNoUnsupportedKeywordAndIsStable(t *testing.T) {
	r := rand.New(rand.NewPCG(29, 30))
	for range 1500 {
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
		for _, openAPI := range []bool{true, false} {
			out, changed := cleanToolSchema(in, openAPI, newRefBudget())
			if !changed && !bytes.Equal(out, in) {
				t.Fatalf("openAPI=%v: reported unchanged but returned other bytes:\n%s\n%s", openAPI, in, out)
			}
			var cleaned any
			if err := json.Unmarshal(out, &cleaned); err != nil {
				t.Fatalf("openAPI=%v: output is not JSON: %v\n%s", openAPI, err, out)
			}
			schemaLevelKeys(cleaned, func(k string, node map[string]any) {
				switch {
				case slices.Contains(unsupportedSchemaKeywords, k):
					t.Fatalf("openAPI=%v: %q is still in\n%s\nfrom\n%s", openAPI, k, out, in)
				case strings.HasPrefix(k, "x-"):
					t.Fatalf("openAPI=%v: %q is still in\n%s", openAPI, k, out)
				case k == "const" || k == "if" || k == "then" || k == "else" || k == "allOf":
					t.Fatalf("openAPI=%v: %q is still in\n%s", openAPI, k, out)
				case openAPI && (k == "additionalProperties" || k == "exclusiveMinimum" || k == "exclusiveMaximum" || k == "multipleOf" || k == "uniqueItems"):
					t.Fatalf("openAPI=%v: %q is still in\n%s", openAPI, k, out)
				case openAPI && k == "type":
					if _, ok := node["type"].(string); !ok {
						t.Fatalf("openAPI=%v: type %v is not one type name in\n%s", openAPI, node["type"], out)
					}
				}
			})
			if again, changed := cleanToolSchema(out, openAPI, newRefBudget()); changed {
				t.Fatalf("openAPI=%v: cleaning the cleaned schema changed it again:\n%s\n%s", openAPI, out, again)
			}
		}
	}
}
