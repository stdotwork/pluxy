package jsonscan

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

var fieldSeeds = []string{
	`{"type":"text","text":"hi"}`,
	`{"type":"tool_use","id":"toolu_1","input":{"id":"inner"}}`,
	` { "id" : 1 , "type" : null } `,
	`{"Type":"text"}`,
	`{"TYPE":"text","type":"x"}`,
	`{"type":"a","type":"b"}`,
	`{"t\u0079pe":"text"}`,
	`{"ty\u017fpe":"text"}`,
	`{"\u0074ext":"x","text":"y"}`,
	`{"text":"\u0020\t\n"}`,
	`{}`,
	`[]`,
	`"type"`,
	`{"type":"text","text":"a\"b\\","id":"\u00e9"}`,
}

func FuzzFieldsMatchesDecoding(f *testing.F) {
	for _, s := range fieldSeeds {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) { checkFields(t, data) })
}

func TestFieldsMatchesDecoding(t *testing.T) {
	for _, s := range fieldSeeds {
		checkFields(t, []byte(s))
	}
}

func checkFields(t *testing.T, data []byte) {
	if !json.Valid(data) {
		return
	}
	keys := []string{"type", "id", "text"}
	values := make([][]byte, len(keys))
	if !Fields(data, keys, values) {
		return
	}
	var asMap map[string]json.RawMessage
	if err := json.Unmarshal(data, &asMap); err != nil {
		t.Fatalf("Fields reported an object for %s, which does not decode as one: %v", data, err)
	}
	var asStruct struct {
		Type json.RawMessage `json:"type"`
		ID   json.RawMessage `json:"id"`
		Text json.RawMessage `json:"text"`
	}
	if err := json.Unmarshal(data, &asStruct); err != nil {
		t.Fatalf("decoding %s: %v", data, err)
	}
	for k, key := range keys {
		if got, want := values[k], asMap[key]; !bytes.Equal(got, want) {
			t.Errorf("%s: Fields gave %s for %q, a map decode %s", data, got, key, want)
		}
	}
	for k, want := range [][]byte{asStruct.Type, asStruct.ID, asStruct.Text} {
		if got := values[k]; !bytes.Equal(got, want) {
			t.Errorf("%s: Fields gave %s for %q, a struct decode %s", data, got, keys[k], want)
		}
	}
}

func TestFieldsRefusesAmbiguousNames(t *testing.T) {
	for _, s := range []string{`{"Type":"text"}`, `{"type":"a","type":"b"}`, `{"t\u0079pe":"text"}`, `{"ty\u017fpe":"text"}`, `[]`, `"x"`} {
		values := make([][]byte, 1)
		if Fields([]byte(s), []string{"type"}, values) {
			t.Errorf("Fields(%s) = true, want false", s)
		}
	}
}

func FuzzSpaceOnlyMatchesTrimSpace(f *testing.F) {
	for _, s := range []string{`""`, `" "`, `"\u0020\n\t"`, `"\u00a0\u3000"`, `" x "`, `"\b"`, `"\ud83d"`, "\"\u2028\"", `"\/"`, `"\u000b\f\r"`, `"\u0085"`, `"" `, ` " x"`} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		var text string
		if !IsString(data) || json.Unmarshal(data, &text) != nil {
			return
		}
		if got, want := SpaceOnly(data), strings.TrimSpace(text) == ""; got != want {
			t.Errorf("SpaceOnly(%s) = %v, want %v", data, got, want)
		}
	})
}

func FuzzMayHoldFindsEveryEncoding(f *testing.F) {
	for _, s := range []string{`{"ttl":"1h"}`, `["\u0031h"]`, `{"a":"1\u0068"}`, `{"\u0031\u0068":0}`, `"1h "`, `{"ttl":"5m"}`} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		var v any
		if json.Unmarshal(data, &v) != nil {
			return
		}
		for _, want := range []string{"1h", "tool_addition"} {
			if holds(v, want) && !MayHold(data, want) {
				t.Errorf("MayHold(%s, %q) = false, but a string there decodes to it", data, want)
			}
		}
	})
}

func holds(v any, s string) bool {
	switch v := v.(type) {
	case string:
		return v == s
	case []any:
		for _, e := range v {
			if holds(e, s) {
				return true
			}
		}
	case map[string]any:
		for k, e := range v {
			if k == s || holds(e, s) {
				return true
			}
		}
	}
	return false
}

func FuzzEachElementMatchesArray(f *testing.F) {
	for _, s := range []string{`[]`, `[1, "a" ,{"b":[2]}, null]`, ` [ [] , {} ] `, `{"a":1}`, `"x"`} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		want, ok := Array(data)
		if !ok {
			return
		}
		var got [][]byte
		EachElement(data, func(v []byte) bool {
			got = append(got, v)
			return true
		})
		if len(got) != len(want) {
			t.Fatalf("EachElement(%s) gave %d elements, Array %d", data, len(got), len(want))
		}
		for i := range got {
			if !bytes.Equal(got[i], want[i]) {
				t.Errorf("EachElement(%s)[%d] = %s, Array %s", data, i, got[i], want[i])
			}
		}
	})
}

func TestEachElementStops(t *testing.T) {
	n := 0
	EachElement([]byte(`[1,2,3]`), func([]byte) bool {
		n++
		return n < 2
	})
	if n != 2 {
		t.Errorf("EachElement called yield %d times after it returned false at 2", n)
	}
}

func FuzzPlainStringIsTheText(f *testing.F) {
	for _, s := range []string{`"abc"`, `"a\"b"`, `"\u0061"`, `"é"`, `""`, `1`, `null`, `"" `, ` "a" `} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		var text string
		if json.Unmarshal(data, &text) != nil || !json.Valid(data) {
			return
		}
		if plain, ok := PlainString(data); ok && string(plain) != text {
			t.Errorf("PlainString(%s) = %q, the string is %q", data, plain, text)
		}
	})
}
