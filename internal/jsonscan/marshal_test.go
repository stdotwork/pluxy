package jsonscan

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

var marshalSeeds = []string{
	"<a&b>", "\"<a&b>\"", "\"\u2028\u2029\"", "\"\xe2\x80\xa8\"", "\"\xe2\x80\"", "\"\xff\xfe\"",
	" { \"b\" : [ 1 , 2 ] , \"a\" : \"<\" } ", "\t\n[ ]\r", "{", "nul", "1 2", "\"\\u003c\"",
	strings.Repeat("[", 9999) + strings.Repeat("]", 9999), strings.Repeat("[", 10000) + strings.Repeat("]", 10000),
	strings.Repeat("[", 10001) + strings.Repeat("]", 10001),
}

func TestMarshalMatchesEncodingJSON(t *testing.T) {
	for _, s := range append(seeds, marshalSeeds...) {
		compareMarshal(t, []byte(s))
	}
}

func FuzzMarshalMatchesEncodingJSON(f *testing.F) {
	for _, s := range append(seeds, marshalSeeds...) {
		f.Add([]byte(s))
	}
	f.Fuzz(compareMarshal)
}

func compareMarshal(t *testing.T, raw []byte) {
	r := json.RawMessage(raw)
	values := []any{
		r, []json.RawMessage{r, json.RawMessage("1")}, []json.RawMessage{}, json.RawMessage(nil), []json.RawMessage(nil),
		map[string]json.RawMessage{"k": r, "<&>": r, "a\u2028": r, "\xff": r, "": nil, string(raw): json.RawMessage("true")},
		map[string]json.RawMessage{}, map[string]json.RawMessage(nil),
		[]map[string]json.RawMessage{{"x": r}, nil, {}}, []map[string]json.RawMessage(nil),
		map[string]any{"m": map[string]any{"r": r, "n": nil, "s": "<s>", "f": 1.5, "raw": string(raw)}, "l": []any{r, "x", 3, nil, []string{"a"}, []json.RawMessage{r}}},
		[]any{map[string]json.RawMessage{"y": r}, []map[string]json.RawMessage{{"z": r}}},
		[]any(nil), map[string]any(nil), nil, string(raw), &r, []any{struct{ R json.RawMessage }{r}},
	}
	for _, v := range values {
		got, gerr := Marshal(v)
		want, werr := json.Marshal(v)
		if errText(gerr) != errText(werr) {
			t.Fatalf("Marshal(%#v) error %q, json.Marshal %q", v, errText(gerr), errText(werr))
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("Marshal(%#v) = %q, json.Marshal gives %q", v, got, want)
		}
	}
}
