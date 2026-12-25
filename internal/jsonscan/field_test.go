package jsonscan

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestFieldValue(t *testing.T) {
	for _, c := range []struct {
		object, name string
		value        string
		known        bool
	}{
		{`{"type":"a","b":1}`, "type", `"a"`, true},
		{`{"b":1}`, "type", ``, true},
		{`{"TYPE":"a"}`, "type", `"a"`, true},
		{`{"type":"a","Type":"b"}`, "type", ``, false},
		{`{"type":"a","type":"a"}`, "type", ``, false},
		{`{"type":{"x":[1]} }`, "type", `{"x":[1]}`, true},
		{`{"type":null}`, "type", `null`, true},
		{`{"typ\u0065":"a"}`, "type", ``, false},
		{`{"b\u0065":1,"type":"a"}`, "type", ``, false},
		{`{"reſponse":1}`, "response", ``, false},
		{`{"types":"a","typ":"b"}`, "type", ``, true},
	} {
		members, ok := Object([]byte(c.object))
		if !ok {
			t.Fatalf("%s: not an object", c.object)
		}
		value, known := FieldValue(members, c.name)
		if string(value) != c.value || known != c.known {
			t.Errorf("FieldValue(%s, %q) = %q, %v; want %q, %v", c.object, c.name, value, known, c.value, c.known)
		}
	}
}

func TestRepeatedField(t *testing.T) {
	for _, c := range []struct {
		object, name string
		repeated     bool
	}{
		{`{"delta":{},"type":"a"}`, "delta", false},
		{`{"delta":{},"Delta":{}}`, "delta", true},
		{`{"type":"a","TYPE":"b"}`, "type", true},
		{`{"b\u0065":1,"delta":{}}`, "delta", true},
		{`{"reſponse":1}`, "response", true},
	} {
		members, ok := Object([]byte(c.object))
		if !ok {
			t.Fatalf("%s: not an object", c.object)
		}
		if got := RepeatedField(members, c.name); got != c.repeated {
			t.Errorf("RepeatedField(%s, %q) = %v; want %v", c.object, c.name, got, c.repeated)
		}
	}
}

func FuzzFieldValueMatchesEncodingJSON(f *testing.F) {
	for _, s := range []string{
		`{"type":"a"}`, `{"TYPE":"a","type":"b"}`, `{"tYpE":1}`, `{"typ\u0065":"a"}`, `{"reſponse":{}}`, `{"RESPONSE":[]}`,
		`{"K":1}`, "{\"\u212a\":1}", `{"type":null}`, `{}`, `{"error":{"a":"b"}, "error" : 2 }`, `{"type_":1,"typ":2}`,
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		members, ok := Object(data)
		if !ok {
			return
		}
		for _, name := range []string{"type", "error", "response", "k", "s"} {
			value, known := FieldValue(members, name)
			if !known {
				continue
			}
			field := reflect.StructField{Name: "F", Type: reflect.TypeFor[json.RawMessage](), Tag: reflect.StructTag(`json:"` + name + `"`)}
			v := reflect.New(reflect.StructOf([]reflect.StructField{field}))
			if json.Unmarshal(data, v.Interface()) != nil {
				continue
			}
			if want := v.Elem().Field(0).Bytes(); string(value) != string(want) {
				t.Errorf("FieldValue(%q, %q) = %q, encoding/json decodes %q", data, name, value, want)
			}
		}
	})
}

func TestIsPlainString(t *testing.T) {
	for v, want := range map[string]bool{`"a"`: true, `""`: true, `"a\"b"`: false, `"\u0061"`: false, `1`: false, `null`: false, ``: false} {
		if got := IsPlainString([]byte(v)); got != want {
			t.Errorf("IsPlainString(%s) = %v, want %v", v, got, want)
		}
	}
}
