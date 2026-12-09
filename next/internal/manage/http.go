package manage

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strings"

	"github.com/stdotwork/pluxy/next/internal/packages"
	"github.com/stdotwork/pluxy/next/management"
)

const MaxBody = 1 << 20

var (
	ErrNotStarted     = errors.New("not applied")
	ErrInvalidInstall = errors.New("invalid install request")
	ErrTooManyUploads = errors.New("too many uploads")
)

func PackageID(r *http.Request) string { return r.PathValue("publisher") + "/" + r.PathValue("name") }

func WriteInstalled(w http.ResponseWriter, v management.Package, err error, notice func(id string) string) {
	if err == nil {
		WriteJSON(w, http.StatusOK, management.PackageReply{Package: v, Notice: notice(v.ID)})
		return
	}
	WritePackage(w, v, err)
}

func WritePackage(w http.ResponseWriter, v management.Package, err error) {
	if err == nil {
		WriteJSON(w, http.StatusOK, management.PackageReply{Package: v})
		return
	}
	var gate *packages.UnverifiedError
	if errors.As(err, &gate) {
		WriteJSON(w, http.StatusConflict, management.GateReply{Error: map[string]string{"code": "unverified", "message": err.Error()}, Gate: gate.Gate})
		return
	}
	code, kind := http.StatusInternalServerError, "internal"
	switch {
	case errors.Is(err, ErrInvalidInstall):
		code, kind = http.StatusBadRequest, "invalid_request"
	case errors.Is(err, ErrTooManyUploads):
		code, kind = http.StatusTooManyRequests, "rate_limit"
	case errors.Is(err, packages.ErrNotFound):
		code, kind = http.StatusNotFound, "not_found"
	case errors.Is(err, packages.ErrRefused), errors.Is(err, ErrNotStarted):
		code, kind = http.StatusUnprocessableEntity, "refused"
	case errors.Is(err, packages.ErrConflict):
		code, kind = http.StatusConflict, "conflict"
	case errors.Is(err, packages.ErrFetch):
		code, kind = http.StatusBadGateway, "fetch_failed"
	}
	body := map[string]any{"error": map[string]string{"code": kind, "message": err.Error()}}
	if v.ID != "" {
		body["package"] = v
	}
	WriteJSON(w, code, body)
}

func ReadBody(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxBody))
	if err == nil {
		return b, true
	}
	var tooBig *http.MaxBytesError
	if errors.As(err, &tooBig) {
		WriteError(w, http.StatusRequestEntityTooLarge, "invalid_request", "request body is too large")
		return nil, false
	}
	WriteError(w, http.StatusBadRequest, "invalid_request", "request body: "+err.Error())
	return nil, false
}

func ReadOptionalJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	b, ok := ReadBody(w, r)
	if !ok {
		return false
	}
	return len(bytes.TrimSpace(b)) == 0 || DecodeJSON(w, b, v)
}

func ReadStrictJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	b, ok := ReadBody(w, r)
	return ok && DecodeJSON(w, b, v)
}

func DecodeJSON(w http.ResponseWriter, b []byte, v any) bool {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		WriteError(w, http.StatusBadRequest, "invalid_request", "request body: "+bodyError(err, v))
		return false
	}
	if dec.Decode(new(any)) != io.EOF {
		WriteError(w, http.StatusBadRequest, "invalid_request", "request body must be one JSON object")
		return false
	}
	return true
}

func bodyError(err error, v any) string {
	var typed *json.UnmarshalTypeError
	if !errors.As(err, &typed) {
		return err.Error()
	}
	got := strings.TrimPrefix(typed.Value, "number ")
	switch typed.Value {
	case "number":
		got = "a number"
	case "string":
		got = "text"
	case "bool":
		got = "true or false"
	case "array":
		got = "a list"
	case "object":
		got = "an object"
	}
	want := jsonKind(typed.Type)
	field := jsonPath(reflect.TypeOf(v), typed.Field)
	if field == "" {
		return fmt.Sprintf("must be %s, not %s", want, got)
	}
	return fmt.Sprintf("%s must be %s, not %s", field, want, got)
}

func jsonPath(t reflect.Type, field string) string {
	if field == "" {
		return ""
	}
	var named []string
	for seg := range strings.SplitSeq(field, ".") {
		for t != nil && (t.Kind() == reflect.Pointer || t.Kind() == reflect.Slice || t.Kind() == reflect.Array || t.Kind() == reflect.Map) {
			t = t.Elem()
		}
		if t == nil || t.Kind() != reflect.Struct {
			named, t = append(named, seg), nil
			continue
		}
		if f, ok := t.FieldByName(seg); ok && f.Anonymous && seg == underPointers(f.Type).Name() {
			t = f.Type
			continue
		}
		named, t = append(named, seg), fieldTyped(t, seg)
	}
	return strings.Join(named, ".")
}

func underPointers(t reflect.Type) reflect.Type {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return t
}

func fieldTyped(t reflect.Type, name string) reflect.Type {
	t = underPointers(t)
	if t.Kind() != reflect.Struct {
		return nil
	}
	for i := range t.NumField() {
		f := t.Field(i)
		if f.Anonymous {
			if inner := fieldTyped(f.Type, name); inner != nil {
				return inner
			}
			continue
		}
		if tag, _, _ := strings.Cut(f.Tag.Get("json"), ","); tag == name || tag == "" && f.Name == name {
			return f.Type
		}
	}
	return nil
}

func jsonKind(t reflect.Type) string {
	switch underPointers(t).Kind() {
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

func ReadJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	b, ok := ReadBody(w, r)
	if !ok {
		return false
	}
	if err := json.Unmarshal(b, v); err != nil {
		WriteError(w, http.StatusBadRequest, "invalid_request", "request body: "+bodyError(err, v))
		return false
	}
	return true
}

func WriteJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func WriteError(w http.ResponseWriter, code int, kind, msg string) {
	WriteJSON(w, code, map[string]any{"error": map[string]string{"code": kind, "message": msg}})
}
