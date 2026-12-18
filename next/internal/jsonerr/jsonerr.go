package jsonerr

import (
	"bytes"
	"encoding"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"slices"
	"strings"
)

var textUnmarshaler = reflect.TypeFor[encoding.TextUnmarshaler]()

func EndsEarly(b []byte) bool {
	err := json.NewDecoder(io.MultiReader(bytes.NewReader(b), strings.NewReader(" "))).Decode(new(any))
	return errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)
}

func Text(err error, target any) string {
	var typed *json.UnmarshalTypeError
	if !errors.As(err, &typed) {
		return err.Error()
	}
	want := kind(typed.Type)
	got := given(typed.Value)
	field := path(reflect.TypeOf(target), typed.Field)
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

const maxWalked = 32

var fieldNamesEveryStep = func() bool {
	var v struct {
		M map[string][]int `json:"m"`
	}
	var typed *json.UnmarshalTypeError
	return errors.As(json.Unmarshal([]byte(`{"m":{"k":[0,"s"]}}`), &v), &typed) && typed.Field != "m"
}()

func path(t reflect.Type, field string) string {
	if field == "" {
		return ""
	}
	segs := strings.Split(field, ".")
	if len(segs) > maxWalked {
		return ""
	}
	if named, ok := walk(t, segs); ok {
		return strings.Join(named, ".")
	}
	return strings.Join(slices.DeleteFunc(segs, wholeLiteral), ".")
}

func walk(t reflect.Type, segs []string) ([]string, bool) {
	if t == nil {
		return nil, false
	}
	if len(segs) == 0 {
		return nil, true
	}
	switch t.Kind() {
	case reflect.Pointer:
		return walk(t.Elem(), segs)
	case reflect.Slice, reflect.Array:
		if fieldNamesEveryStep {
			if !wholeLiteral(segs[0]) {
				return nil, false
			}
			segs = segs[1:]
		}
		return walk(t.Elem(), segs)
	case reflect.Map:
		if !fieldNamesEveryStep {
			return walk(t.Elem(), segs)
		}
		for n := 1; n <= len(segs); n++ {
			if named, ok := walk(t.Elem(), segs[n:]); ok {
				return named, true
			}
		}
		return nil, false
	case reflect.Struct:
		f, ok := member(t, segs[0])
		if !ok {
			return nil, false
		}
		rest, ok := walk(f.typ, segs[1:])
		if !ok {
			return nil, false
		}
		if f.embedded {
			return rest, true
		}
		return append([]string{f.name}, rest...), true
	}
	return nil, false
}

type field struct {
	name     string
	typ      reflect.Type
	embedded bool
}

func member(t reflect.Type, seg string) (field, bool) {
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
					if f.Name == seg {
						return field{name: f.Name, typ: inner, embedded: true}, true
					}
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
		if f.name == seg {
			return f, true
		}
	}
	for _, f := range all {
		if strings.EqualFold(f.name, seg) {
			return f, true
		}
	}
	return field{}, false
}
