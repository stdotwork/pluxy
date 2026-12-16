package respond

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/stdotwork/pluxy/next/internal/jsonerr"
	"github.com/stdotwork/pluxy/next/management"
)

const MaxBody = 1 << 20

func JSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func Error(w http.ResponseWriter, status int, code, msg string) {
	JSON(w, status, management.ErrorBody{Error: management.ErrorDetail{Code: code, Message: msg}})
}

func Body(w http.ResponseWriter, r *http.Request, limit int64) ([]byte, bool) {
	b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	if err == nil {
		return b, true
	}
	var tooBig *http.MaxBytesError
	if errors.As(err, &tooBig) {
		Error(w, http.StatusRequestEntityTooLarge, "invalid_request", "request body is too large")
		return nil, false
	}
	Error(w, http.StatusBadRequest, "invalid_request", "request body: "+err.Error())
	return nil, false
}

func ReadJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	b, ok := Body(w, r, MaxBody)
	return ok && Decode(w, b, v)
}

func Decode(w http.ResponseWriter, b []byte, v any) bool {
	if err := json.Unmarshal(b, v); err != nil {
		Error(w, http.StatusBadRequest, "invalid_request", "request body: "+jsonerr.Text(err, b, v))
		return false
	}
	return true
}

func ReadStrict(w http.ResponseWriter, r *http.Request, v any) bool {
	b, ok := Body(w, r, MaxBody)
	return ok && DecodeStrict(w, b, v)
}

func ReadOptional(w http.ResponseWriter, r *http.Request, v any) bool {
	b, ok := Body(w, r, MaxBody)
	if !ok {
		return false
	}
	return len(bytes.TrimSpace(b)) == 0 || DecodeStrict(w, b, v)
}

func DecodeStrict(w http.ResponseWriter, b []byte, v any) bool {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		Error(w, http.StatusBadRequest, "invalid_request", "request body: "+jsonerr.Text(err, b, v))
		return false
	}
	if dec.Decode(new(any)) != io.EOF {
		Error(w, http.StatusBadRequest, "invalid_request", "request body must be one JSON object")
		return false
	}
	return true
}

func Mux(mux *http.ServeMux, w http.ResponseWriter, r *http.Request, what string) {
	h, pattern := mux.Handler(r)
	if pattern != "" {
		mux.ServeHTTP(w, r)
		return
	}
	miss := &unrouted{header: http.Header{}}
	h.ServeHTTP(miss, r)
	if miss.status == http.StatusMethodNotAllowed {
		allow := miss.header.Get("Allow")
		w.Header().Set("Allow", allow)
		Error(w, http.StatusMethodNotAllowed, "method_not_allowed", fmt.Sprintf("%s takes %s, not %s", r.URL.Path, allow, r.Method))
		return
	}
	Error(w, http.StatusNotFound, "not_found", "no "+what+" route at "+r.URL.Path)
}

type unrouted struct {
	header http.Header
	status int
}

func (u *unrouted) Header() http.Header         { return u.header }
func (u *unrouted) Write(b []byte) (int, error) { return len(b), nil }
func (u *unrouted) WriteHeader(status int)      { u.status = status }
