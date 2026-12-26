package main

import (
	"bytes"
	"encoding/json"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/extensions/internal/schematest"
)

var unsupportedSchemaKeywords = []string{
	"$schema", "$defs", "definitions", "$id", "id", "$anchor", "$vocabulary", "$dynamicRef", "$dynamicAnchor", "$comment",
	"$ref", "propertyNames", "patternProperties", "dependentRequired", "dependentSchemas", "dependencies", "not",
	"unevaluatedProperties", "unevaluatedItems", "additionalItems", "contentSchema", "contentMediaType", "contentEncoding",
	"readOnly", "writeOnly", "deprecated", "discriminator", "enumDescriptions", "enumTitles", "prefill", "encrypted",
}

func TestCleanToolSchemaLeavesNoUnsupportedKeywordAndIsStable(t *testing.T) {
	r := rand.New(rand.NewPCG(29, 30))
	for range 1500 {
		in, err := json.Marshal(schematest.RandomRoot(r))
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
			schematest.LevelKeys(cleaned, func(k string, node map[string]any) {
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
