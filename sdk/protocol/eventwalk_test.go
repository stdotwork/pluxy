package protocol

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

var rawMessageType = reflect.TypeFor[json.RawMessage]()

type eventFill struct {
	t       *testing.T
	text    func(path string) string
	counter int64
	paths   []string
}

func (f *eventFill) fill(v reflect.Value, path string) {
	f.t.Helper()
	switch v.Kind() {
	case reflect.String:
		v.SetString(f.text(path))
		f.paths = append(f.paths, path)
	case reflect.Bool:
		v.SetBool(true)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		f.counter++
		v.SetInt(f.counter)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		f.counter++
		v.SetUint(uint64(f.counter))
	case reflect.Float32, reflect.Float64:
		f.counter++
		v.SetFloat(float64(f.counter) + 0.5)
	case reflect.Pointer:
		v.Set(reflect.New(v.Type().Elem()))
		f.fill(v.Elem(), path)
	case reflect.Struct:
		for i := range v.NumField() {
			field := v.Type().Field(i)
			if !field.IsExported() {
				f.t.Fatalf("%s.%s is unexported: the field walker cannot reach it", path, field.Name)
			}
			if field.Tag.Get("json") == "-" {
				continue
			}
			f.fill(v.Field(i), join(path, field.Name))
		}
	case reflect.Slice:
		switch {
		case v.Type() == rawMessageType:
			b, err := json.Marshal(map[string]string{"k": f.text(path)})
			if err != nil {
				f.t.Fatal(err)
			}
			v.SetBytes(b)
			f.paths = append(f.paths, path)
		case v.Type().Elem().Kind() == reflect.Uint8:
			v.SetBytes([]byte(f.text(path)))
			f.paths = append(f.paths, path)
		default:
			v.Set(reflect.MakeSlice(v.Type(), 1, 1))
			f.fill(v.Index(0), path+"[]")
		}
	case reflect.Map:
		if v.Type().Key().Kind() != reflect.String {
			f.t.Fatalf("%s: the field walker fills only maps with string keys, not %s", path, v.Type())
		}
		key := reflect.New(v.Type().Key()).Elem()
		key.SetString(f.text(path + "<key>"))
		f.paths = append(f.paths, path+"<key>")
		val := reflect.New(v.Type().Elem()).Elem()
		f.fill(val, path+"[]")
		v.Set(reflect.MakeMap(v.Type()))
		v.SetMapIndex(key, val)
	default:
		f.t.Fatalf("%s is a %s: the field walker does not know how to fill it", path, v.Type())
	}
}

func join(path, name string) string {
	if path == "" {
		return name
	}
	return path + "." + name
}

func filledEvent[T any](t *testing.T, text func(path string) string) (T, []string) {
	t.Helper()
	var v T
	f := &eventFill{t: t, text: text}
	f.fill(reflect.ValueOf(&v).Elem(), "")
	return v, f.paths
}

func walkText(v reflect.Value, path string, visit func(path, text string)) {
	switch v.Kind() {
	case reflect.String:
		visit(path, v.String())
	case reflect.Pointer, reflect.Interface:
		if !v.IsNil() {
			walkText(v.Elem(), path, visit)
		}
	case reflect.Struct:
		for i := range v.NumField() {
			field := v.Type().Field(i)
			if field.IsExported() && field.Tag.Get("json") != "-" {
				walkText(v.Field(i), join(path, field.Name), visit)
			}
		}
	case reflect.Slice:
		if v.Type() == rawMessageType || v.Type().Elem().Kind() == reflect.Uint8 {
			visit(path, string(v.Bytes()))
			return
		}
		for i := range v.Len() {
			walkText(v.Index(i), path+"[]", visit)
		}
	case reflect.Map:
		for _, key := range v.MapKeys() {
			walkText(key, path+"<key>", visit)
			walkText(v.MapIndex(key), path+"[]", visit)
		}
	}
}

func TestEventWalkerFillsAndReadsEveryKindOfField(t *testing.T) {
	type inner struct {
		Name string
		Skip string `json:"-"`
	}
	type shape struct {
		Text    string
		Count   int
		Flag    bool
		Ptr     *inner
		List    []inner
		Words   []string
		Bytes   []byte
		Raw     json.RawMessage
		Headers map[string]string
		Nested  map[string][]inner
	}
	got, paths := filledEvent[shape](t, func(path string) string { return "@" + path + "@" })
	want := []string{
		"Text", "Ptr.Name", "List[].Name", "Words[]", "Bytes", "Raw", "Headers<key>", "Headers[]",
		"Nested<key>", "Nested[][].Name",
	}
	if !reflect.DeepEqual(paths, want) {
		t.Errorf("filled paths = %q, want %q", paths, want)
	}
	if got.Count == 0 || !got.Flag || got.Ptr.Skip != "" || got.List[0].Skip != "" {
		t.Errorf("filled = %+v", got)
	}
	seen := map[string]string{}
	walkText(reflect.ValueOf(got), "", func(path, text string) { seen[path] = text })
	if len(seen) != len(want) {
		t.Errorf("walkText saw %d texts %v, want %d", len(seen), seen, len(want))
	}
	for _, path := range want {
		if !strings.Contains(seen[path], "@"+path+"@") {
			t.Errorf("walkText at %q saw %q", path, seen[path])
		}
	}
}
