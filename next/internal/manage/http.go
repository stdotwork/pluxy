package manage

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/stdotwork/pluxy/next/internal/jsonerr"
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
		WriteError(w, http.StatusBadRequest, "invalid_request", "request body: "+jsonerr.Text(err, v))
		return false
	}
	if dec.Decode(new(any)) != io.EOF {
		WriteError(w, http.StatusBadRequest, "invalid_request", "request body must be one JSON object")
		return false
	}
	return true
}

func ReadJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	b, ok := ReadBody(w, r)
	if !ok {
		return false
	}
	if err := json.Unmarshal(b, v); err != nil {
		WriteError(w, http.StatusBadRequest, "invalid_request", "request body: "+jsonerr.Text(err, v))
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
