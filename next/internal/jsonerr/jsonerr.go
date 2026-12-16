package jsonerr

import (
	"bytes"
	"encoding"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strings"
)

var (
	textUnmarshaler = reflect.TypeFor[encoding.TextUnmarshaler]()
	jsonUnmarshaler = reflect.TypeFor[json.Unmarshaler]()
)

func EndsEarly(b []byte) bool {
	err := json.NewDecoder(io.MultiReader(bytes.NewReader(b), strings.NewReader(" "))).Decode(new(any))
	return errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)
}

func Text(err error, body []byte, target any) string {
	var typed *json.UnmarshalTypeError
	if !errors.As(err, &typed) {
		return err.Error()
	}
	want := kind(typed.Type)
	got := given(typed.Value)
	field := path(body, typed, reflect.TypeOf(target))
	subject := field
	if subject == "" {
		subject = "the value"
	}
	if strings.HasPrefix(want, "a whole number") && wholeLiteral(got) && !(strings.HasPrefix(got, "-") && want != "a whole number") {
		return fmt.Sprintf("%s is out of range: %s", subject, got)
	}
	if field == "" {
		return fmt.Sprintf("must be %s, not %s", want, got)
	}
	return fmt.Sprintf("%s must be %s, not %s", field, want, got)
}

func given(value string) string {
	switch value {
	case "number":
		return "a number"
	case "string":
		return "text"
	case "bool":
		return "true or false"
	case "array":
		return "a list"
	case "object":
		return "an object"
	}
	return strings.TrimPrefix(value, "number ")
}

func wholeLiteral(s string) bool {
	digits := strings.TrimPrefix(s, "-")
	return digits != "" && strings.Trim(digits, "0123456789") == ""
}

func kind(t reflect.Type) string {
	if t == nil {
		return "another kind of value"
	}
	if t.Implements(textUnmarshaler) || reflect.PointerTo(t).Implements(textUnmarshaler) {
		return "text"
	}
	t = underPointers(t)
	switch t.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return "a whole number"
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return "a whole number of 0 or more"
	case reflect.Float32, reflect.Float64:
		return "a number"
	case reflect.String:
		return "text"
	case reflect.Bool:
		return "true or false"
	case reflect.Slice, reflect.Array:
		return "a list"
	case reflect.Map, reflect.Struct:
		return "an object"
	}
	return "another kind of value"
}

func underPointers(t reflect.Type) reflect.Type {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return t
}

type step struct {
	key   string
	index bool
}

func path(body []byte, typed *json.UnmarshalTypeError, t reflect.Type) string {
	steps, ok := locate(body, typed.Offset, typed.Value)
	if !ok {
		return ""
	}
	var named []string
	for _, st := range steps {
		t = underPointers(t)
		if t == nil || t.Implements(jsonUnmarshaler) || reflect.PointerTo(t).Implements(jsonUnmarshaler) {
			return ""
		}
		switch t.Kind() {
		case reflect.Slice, reflect.Array:
			if !st.index {
				return ""
			}
			t = t.Elem()
		case reflect.Map:
			if st.index {
				return ""
			}
			t = t.Elem()
		case reflect.Struct:
			if st.index {
				return ""
			}
			f, ok := lookup(t, st.key)
			if !ok {
				return ""
			}
			named = append(named, f.name)
			t = f.typ
		default:
			return ""
		}
	}
	return strings.Join(named, ".")
}

type frame struct {
	object    bool
	key       string
	expectKey bool
}

func locate(body []byte, offset int64, value string) ([]step, bool) {
	dec := json.NewDecoder(bytes.NewReader(body))
	var stack []frame
	for {
		tok, err := dec.Token()
		if err != nil {
			return nil, false
		}
		top := len(stack) - 1
		if top >= 0 && stack[top].object && stack[top].expectKey {
			if key, isKey := tok.(string); isKey {
				stack[top].key = key
				stack[top].expectKey = false
				continue
			}
		}
		delim, isDelim := tok.(json.Delim)
		if isDelim && (delim == ']' || delim == '}') {
			stack = stack[:top]
			finish(stack)
			continue
		}
		if dec.InputOffset() == offset {
			if !sameKind(tok, value) {
				return nil, false
			}
			steps := make([]step, len(stack))
			for i, f := range stack {
				steps[i] = step{key: f.key, index: !f.object}
			}
			return steps, true
		}
		if isDelim {
			stack = append(stack, frame{object: delim == '{', expectKey: delim == '{'})
			continue
		}
		finish(stack)
	}
}

func finish(stack []frame) {
	if len(stack) == 0 {
		return
	}
	top := &stack[len(stack)-1]
	if top.object {
		top.expectKey = true
	}
}

func sameKind(tok json.Token, value string) bool {
	word, _, _ := strings.Cut(value, " ")
	switch word {
	case "number":
		_, ok := tok.(float64)
		return ok
	case "string":
		_, ok := tok.(string)
		return ok
	case "bool":
		_, ok := tok.(bool)
		return ok
	case "array":
		return tok == json.Delim('[')
	case "object":
		return tok == json.Delim('{')
	}
	return true
}

type field struct {
	name string
	typ  reflect.Type
}

func lookup(t reflect.Type, key string) (field, bool) {
	var all []field
	seen := map[reflect.Type]bool{}
	level := []reflect.Type{t}
	for len(level) > 0 {
		var deeper []reflect.Type
		for _, st := range level {
			if seen[st] {
				continue
			}
			seen[st] = true
			for i := range st.NumField() {
				f := st.Field(i)
				name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
				if name == "-" {
					continue
				}
				inner := underPointers(f.Type)
				if f.Anonymous && name == "" && inner.Kind() == reflect.Struct {
					deeper = append(deeper, inner)
					continue
				}
				if !f.IsExported() {
					continue
				}
				if name == "" {
					name = f.Name
				}
				all = append(all, field{name: name, typ: f.Type})
			}
		}
		level = deeper
	}
	for _, f := range all {
		if f.name == key {
			return f, true
		}
	}
	for _, f := range all {
		if strings.EqualFold(f.name, key) {
			return f, true
		}
	}
	return field{}, false
}
