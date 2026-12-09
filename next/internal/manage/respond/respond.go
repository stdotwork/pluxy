package respond

import (
	"bytes"
	"encoding/json"
	"errors"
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
		Error(w, http.StatusBadRequest, "invalid_request", "request body: "+jsonerr.Text(err, v))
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
		Error(w, http.StatusBadRequest, "invalid_request", "request body: "+jsonerr.Text(err, v))
		return false
	}
	if dec.Decode(new(any)) != io.EOF {
		Error(w, http.StatusBadRequest, "invalid_request", "request body must be one JSON object")
		return false
	}
	return true
}
