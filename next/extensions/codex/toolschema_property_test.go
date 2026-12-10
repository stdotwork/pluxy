package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
)

var (
	harmlessPatternAtoms = []string{"a", "b+", "[a-z]", `\d`, "(ab)", `\(`, `\?=`, "[(?=]", "[^]x]", ".", "^", "$", `\\p`, `[\p]`, "(?:x|y)", "(?i)z"}
	rejectedPatternAtoms = []string{"(?=x)", "(?!y)", `\p{L}`, `\P{Lu}`, `\0`, "(?=", "(?!"}
)

func randomPattern(r *rand.Rand, withRejected bool) (string, bool) {
	var b strings.Builder
	rejected := false
	for range 1 + r.IntN(5) {
		if withRejected && r.IntN(3) == 0 {
			b.WriteString(rejectedPatternAtoms[r.IntN(len(rejectedPatternAtoms))])
			rejected = true
		} else {
			b.WriteString(harmlessPatternAtoms[r.IntN(len(harmlessPatternAtoms))])
		}
	}
	return b.String(), rejected
}

func TestRejectedPatternIsExactlyThePatternsWithAnUnsupportedConstruct(t *testing.T) {
	r := rand.New(rand.NewPCG(19, 20))
	for range 20000 {
		pattern, want := randomPattern(r, true)
		if got := rejectedPattern(pattern); got != want {
			t.Fatalf("rejectedPattern(%q) = %v, want %v", pattern, got, want)
		}
	}
}

func randomNumberLiteral(r *rand.Rand) string {
	var b strings.Builder
	if r.IntN(2) == 0 {
		b.WriteByte('-')
	}
	n := 1 + r.IntN(24)
	b.WriteByte(byte('1' + r.IntN(9)))
	for range n - 1 {
		b.WriteByte(byte('0' + r.IntN(10)))
	}
	if r.IntN(3) == 0 {
		b.WriteByte('.')
		for range 1 + r.IntN(4) {
			b.WriteByte(byte('0' + r.IntN(10)))
		}
	}
	if r.IntN(3) == 0 {
		b.WriteString([]string{"e", "E", "e+", "e-"}[r.IntN(4)])
		fmt.Fprint(&b, r.IntN(30))
	}
	return b.String()
}

func TestBoundsAreDroppedExactlyWhenTheyAreIntegersOutsideInt64(t *testing.T) {
	r := rand.New(rand.NewPCG(21, 22))
	maxRat := new(big.Rat).SetInt64(math.MaxInt64)
	minRat := new(big.Rat).SetInt64(math.MinInt64)
	literals := []string{"0", "-0", "0.0", "9223372036854775807", "9223372036854775808", "-9223372036854775808", "-9223372036854775809",
		"9.223372036854775807e18", "9.223372036854775808e18", "1e19", "1E+19", "92233720368547758080e-1", "92233720368547758070e-1", "0.5", "1e-5"}
	for range 6000 {
		literals = append(literals, randomNumberLiteral(r))
	}
	for _, lit := range literals {
		value, ok := new(big.Rat).SetString(lit)
		if !ok {
			t.Fatalf("test literal %q does not parse", lit)
		}
		dropped := value.IsInt() && (value.Cmp(maxRat) > 0 || value.Cmp(minRat) < 0)
		for _, keyword := range boundKeywords {
			in := fmt.Sprintf(`{"type":"object","properties":{"n":{"type":"integer","%s":%s,"description":"d"}}}`, keyword, lit)
			out, changed := fixSchema(json.RawMessage(in))
			if changed != dropped {
				t.Fatalf("%s %s: changed = %v, want %v", keyword, lit, changed, dropped)
			}
			var got struct {
				Properties map[string]map[string]json.RawMessage `json:"properties"`
			}
			if err := json.Unmarshal(out, &got); err != nil {
				t.Fatal(err)
			}
			_, kept := got.Properties["n"][keyword]
			if kept == dropped {
				t.Fatalf("%s %s: kept = %v, want %v", keyword, lit, kept, !dropped)
			}
			if string(got.Properties["n"]["description"]) != `"d"` {
				t.Fatalf("%s %s: the description was changed: %s", keyword, lit, out)
			}
		}
	}
}

func TestUnionOfConstsBecomesAnEnumOnlyWhenItIsEightDistinctBareConsts(t *testing.T) {
	r := rand.New(rand.NewPCG(23, 24))
	values := []string{`"a"`, `"b"`, `"c"`, `"d"`, `"e"`, `"f"`, `"g"`, `"h"`, `"i"`, `1`, `2`, `true`, `false`, `null`, `1.0`, `1e0`, `"a"`}
	for range 3000 {
		count := 1 + r.IntN(12)
		var branches []string
		seen := map[string]bool{}
		distinct, bare := true, true
		for range count {
			v := values[r.IntN(len(values))]
			key := v
			switch v {
			case `1.0`, `1e0`:
				key = `1`
			}
			if seen[key] {
				distinct = false
			}
			seen[key] = true
			branch := `"const":` + v
			if r.IntN(10) == 0 {
				branch += `,"type":"string"`
				bare = false
			} else if r.IntN(5) == 0 {
				branch += `,"description":"x"`
			}
			branches = append(branches, "{"+branch+"}")
		}
		keyword := []string{"oneOf", "anyOf"}[r.IntN(2)]
		in := `{"type":"object","properties":{"p":{"` + keyword + `":[` + strings.Join(branches, ",") + `],"description":"keep"}}}`
		out, changed := fixSchema(json.RawMessage(in))
		want := count >= 8 && distinct && bare
		if changed != want {
			t.Fatalf("%s: changed = %v, want %v", in, changed, want)
		}
		if !want {
			if string(out) != in {
				t.Fatalf("%s: rewritten to %s", in, out)
			}
			continue
		}
		var got struct {
			Properties map[string]map[string]json.RawMessage `json:"properties"`
		}
		if err := json.Unmarshal(out, &got); err != nil {
			t.Fatal(err)
		}
		p := got.Properties["p"]
		if _, still := p[keyword]; still || string(p["description"]) != `"keep"` {
			t.Fatalf("%s: became %s", in, out)
		}
		var enum []json.RawMessage
		if err := json.Unmarshal(p["enum"], &enum); err != nil || len(enum) != count {
			t.Fatalf("%s: enum %s, want %d values", in, p["enum"], count)
		}
	}
}

func randomToolSchema(r *rand.Rand, depth int, defects bool) map[string]any {
	kinds := []string{"string", "integer", "number", "boolean", "array", "object", "union"}
	if depth <= 0 {
		kinds = kinds[:4]
	}
	s := map[string]any{}
	if r.IntN(3) == 0 {
		s["description"] = "d"
	}
	switch kinds[r.IntN(len(kinds))] {
	case "string":
		s["type"] = "string"
		if r.IntN(2) == 0 {
			p, _ := randomPattern(r, defects)
			s["pattern"] = p
		}
	case "integer", "number":
		s["type"] = "integer"
		bounds := []string{"0", "-5", "9223372036854775807", "1.5", "1e3"}
		if defects {
			bounds = append(bounds, "9223372036854775808", "-9223372036854775809", "1e19", "100000000000000000000")
		}
		if r.IntN(2) == 0 {
			s[boundKeywords[r.IntN(len(boundKeywords))]] = json.Number(bounds[r.IntN(len(bounds))])
		}
	case "boolean":
		s["type"] = "boolean"
	case "array":
		s["type"] = "array"
		if r.IntN(2) == 0 || !defects {
			s["items"] = randomToolSchema(r, depth-1, defects)
		}
	case "object":
		s["type"] = "object"
		props := map[string]any{}
		var names []any
		for i := range r.IntN(4) {
			name := fmt.Sprint("p", i)
			props[name] = randomToolSchema(r, depth-1, defects)
			if r.IntN(2) == 0 {
				names = append(names, name)
			}
		}
		s["properties"] = props
		if len(names) > 0 {
			s["required"] = names
		}
		switch r.IntN(8) {
		case 0:
			s["additionalProperties"] = false
		case 1:
			s["additionalProperties"] = true
		}
	case "union":
		s["anyOf"] = []any{randomToolSchema(r, depth-1, defects), randomToolSchema(r, depth-1, defects)}
	}
	return s
}

func eachSchemaNode(v any, visit func(map[string]any)) {
	switch s := v.(type) {
	case []any:
		for _, item := range s {
			eachSchemaNode(item, visit)
		}
	case map[string]any:
		visit(s)
		for _, k := range []string{"properties", "$defs", "definitions"} {
			if m, ok := s[k].(map[string]any); ok {
				for _, sub := range m {
					eachSchemaNode(sub, visit)
				}
			}
		}
		for _, k := range []string{"items", "anyOf", "oneOf", "allOf", "additionalProperties"} {
			eachSchemaNode(s[k], visit)
		}
	}
}

func decodeSchema(t *testing.T, raw []byte) map[string]any {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var out map[string]any
	if err := dec.Decode(&out); err != nil {
		t.Fatalf("schema %s: %v", raw, err)
	}
	return out
}

func TestFixSchemaLeavesNoRejectedFormAndLeavesCleanSchemasAlone(t *testing.T) {
	r := rand.New(rand.NewPCG(25, 26))
	for range 4000 {
		clean := map[string]any{"type": "object", "properties": map[string]any{"v": randomToolSchema(r, 3, false)}}
		in, err := json.Marshal(clean)
		if err != nil {
			t.Fatal(err)
		}
		if out, changed := fixSchema(in); changed || !bytes.Equal(out, in) {
			t.Fatalf("a schema with nothing to fix was rewritten:\n%s\n%s", in, out)
		}

		dirty := randomToolSchema(r, 3, true)
		in, err = json.Marshal(dirty)
		if err != nil {
			t.Fatal(err)
		}
		out, _ := fixSchema(in)
		eachSchemaNode(decodeSchema(t, out), func(s map[string]any) {
			if p, ok := s["pattern"].(string); ok && rejectedPattern(p) {
				t.Fatalf("pattern %q is still in %s", p, out)
			}
			for _, k := range boundKeywords {
				if n, ok := s[k].(json.Number); ok {
					if v, _ := new(big.Rat).SetString(string(n)); v.IsInt() && (v.Cmp(new(big.Rat).SetInt64(math.MaxInt64)) > 0 || v.Cmp(new(big.Rat).SetInt64(math.MinInt64)) < 0) {
						t.Fatalf("bound %s %s is still in %s", k, n, out)
					}
				}
			}
			if s["type"] == "array" {
				if _, ok := s["items"]; !ok {
					t.Fatalf("an array has no items in %s", out)
				}
			}
		})
		if again, changed := fixSchema(out); changed || !bytes.Equal(again, out) {
			t.Fatalf("fixing a fixed schema changed it again:\n%s\n%s", out, again)
		}
	}
}

func TestStrictModeClosesEveryObjectAndRequiresEveryProperty(t *testing.T) {
	r := rand.New(rand.NewPCG(27, 28))
	closedAny, offAny := false, false
	for range 4000 {
		in, err := json.Marshal(randomToolSchema(r, 3, true))
		if err != nil {
			t.Fatal(err)
		}
		out, _, strictOff := fixSchemaForMode(in, true)
		if strictOff {
			offAny = true
			continue
		}
		closedAny = true
		eachSchemaNode(decodeSchema(t, out), func(s map[string]any) {
			props, ok := s["properties"].(map[string]any)
			if !ok {
				return
			}
			if s["additionalProperties"] != false {
				t.Fatalf("an object with properties is not closed in %s", out)
			}
			required, _ := s["required"].([]any)
			for name := range props {
				if !slices.Contains(required, any(name)) {
					t.Fatalf("property %s is not required in %s", name, out)
				}
			}
		})
		if again, _, off := fixSchemaForMode(out, true); off || !bytes.Equal(again, out) {
			t.Fatalf("making a strict schema strict again changed it (off=%v):\n%s\n%s", off, out, again)
		}
	}
	if !closedAny || !offAny {
		t.Fatalf("the generator reached strict (%v) and strict-off (%v) schemas: both must happen", closedAny, offAny)
	}
}
