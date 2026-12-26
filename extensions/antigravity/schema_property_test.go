package main

import (
	"bytes"
	"encoding/json"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/stdotwork/pluxy/extensions/internal/schematest"
)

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

func TestCleanSchemaLeavesNoUnsupportedKeywordInAnyMode(t *testing.T) {
	r := rand.New(rand.NewPCG(31, 32))
	modes := []schemaMode{{}, {response: true}, {claude: true}, {keepTitle: true}, {claude: true, keepTitle: true}, {response: true, keepTitle: true}}
	for range 1200 {
		in, err := json.Marshal(schematest.RandomRoot(r))
		if err != nil {
			t.Fatal(err)
		}
		for _, mode := range modes {
			out := cleanSchema(in, mode)
			var cleaned any
			if err := json.Unmarshal(out, &cleaned); err != nil {
				t.Fatalf("%+v: output is not JSON: %v\n%s", mode, err, out)
			}
			schematest.LevelKeys(cleaned, func(k string, node map[string]any) {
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
