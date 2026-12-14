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

func path(t reflect.Type, field string) string {
	if field == "" {
		return ""
	}
	var named []string
	for seg := range strings.SplitSeq(field, ".") {
		for t != nil && (t.Kind() == reflect.Pointer || t.Kind() == reflect.Slice || t.Kind() == reflect.Array || t.Kind() == reflect.Map) {
			t = t.Elem()
		}
		next, embedded := member(t, seg)
		if !embedded {
			named = append(named, seg)
		}
		t = next
	}
	return strings.Join(named, ".")
}

func member(t reflect.Type, seg string) (reflect.Type, bool) {
	if t == nil || t.Kind() != reflect.Struct {
		return nil, false
	}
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
						return inner, true
					}
					deeper = append(deeper, inner)
					continue
				}
				if name == "" {
					name = f.Name
				}
				if name == seg {
					return f.Type, false
				}
			}
		}
		level = deeper
	}
	return nil, false
}
