package mcpserver

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
)

const (
	MaxBody = 1 << 20

	CodeParseError     = -32700
	CodeInvalidRequest = -32600
	codeNotFound       = -32601
	codeHeaderMismatch = -32020
	codeUnsupported    = -32022

	versionHeader   = "MCP-Protocol-Version"
	methodHeader    = "Mcp-Method"
	nameHeader      = "Mcp-Name"
	noHeaderVersion = "2025-03-26"
)

type transportError struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Error   rpcError        `json:"error"`
}

func WriteError(w http.ResponseWriter, status, code int, message string) {
	writeError(w, status, nil, rpcError{Code: code, Message: message})
}

func writeError(w http.ResponseWriter, status int, id json.RawMessage, e rpcError) {
	b, _ := json.Marshal(transportError{JSONRPC: "2.0", ID: id, Error: e})
	writeJSON(w, status, b)
}

func writeJSON(w http.ResponseWriter, status int, b []byte) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	w.Write(b)
}

func SameOrigin(r *http.Request) bool {
	if len(r.Header.Values("Origin")) == 0 {
		return true
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	return strings.EqualFold(r.Header.Get("Origin"), scheme+"://"+r.Host)
}

type envelope struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

func (s *Server) Post(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxBody))
	var tooLarge *http.MaxBytesError
	switch {
	case errors.As(err, &tooLarge):
		WriteError(w, http.StatusRequestEntityTooLarge, CodeInvalidRequest, fmt.Sprintf("the message is larger than %d MiB", MaxBody>>20))
		return
	case err != nil:
		WriteError(w, http.StatusBadRequest, CodeParseError, "the message could not be read: "+err.Error())
		return
	}
	body = bytes.TrimSpace(body)
	if !json.Valid(body) {
		WriteError(w, http.StatusBadRequest, CodeParseError, "parse error: the body is not JSON")
		return
	}
	var m envelope
	if body[0] != '{' || json.Unmarshal(body, &m) != nil {
		WriteError(w, http.StatusBadRequest, CodeInvalidRequest, "the body must be one JSON-RPC request or notification")
		return
	}
	version, sent := headerVersion(r)
	if !slices.Contains(supported(), version) {
		writeError(w, http.StatusBadRequest, m.ID, rpcError{Code: codeUnsupported, Message: "Unsupported protocol version",
			Data: map[string]any{"supported": supported(), "requested": version}})
		return
	}
	if len(m.ID) == 0 || m.Method == "" {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	if problem := mismatch(r, m, version, sent); problem != "" {
		writeError(w, http.StatusBadRequest, m.ID, rpcError{Code: codeHeaderMismatch, Message: "Header mismatch: " + problem})
		return
	}
	out := s.Answer(r.Context(), body)
	status := http.StatusOK
	var answered struct {
		Error *rpcError `json:"error"`
	}
	if json.Unmarshal(out, &answered) == nil && answered.Error != nil {
		switch {
		case answered.Error.Code == codeNotFound && slices.Contains(modernVersions, version):
			status = http.StatusNotFound
		case answered.Error.Code == codeUnsupported, answered.Error.Code == CodeParseError:
			status = http.StatusBadRequest
		}
	}
	writeJSON(w, status, out)
}

func headerVersion(r *http.Request) (string, bool) {
	if v := r.Header.Values(versionHeader); len(v) > 0 {
		return strings.TrimSpace(v[0]), true
	}
	return noHeaderVersion, false
}

func mismatch(r *http.Request, m envelope, version string, sent bool) string {
	var params struct {
		Meta map[string]json.RawMessage `json:"_meta"`
		Name *string                    `json:"name"`
		URI  *string                    `json:"uri"`
	}
	json.Unmarshal(m.Params, &params)
	raw, inBody := params.Meta[metaPrefix+"protocolVersion"]
	var bodyVersion string
	json.Unmarshal(raw, &bodyVersion)
	switch {
	case !sent && inBody:
		return fmt.Sprintf("the %s header is missing, and the body names protocol version %q", versionHeader, bodyVersion)
	case inBody && bodyVersion != version:
		return fmt.Sprintf("%s header value %q does not match body value %q", versionHeader, version, bodyVersion)
	case !slices.Contains(modernVersions, version):
		return ""
	case !inBody:
		return fmt.Sprintf("%s header value %q has no %sprotocolVersion in the body's _meta to match", versionHeader, version, metaPrefix)
	}
	method, problem := plainHeader(r, methodHeader, false)
	if problem != "" {
		return problem
	}
	if method != m.Method {
		return fmt.Sprintf("%s header value %q does not match body value %q", methodHeader, method, m.Method)
	}
	var want *string
	switch m.Method {
	case "tools/call", "prompts/get":
		want = params.Name
	case "resources/read":
		want = params.URI
	default:
		return ""
	}
	name, problem := plainHeader(r, nameHeader, true)
	switch {
	case problem != "":
		return problem
	case want == nil:
		return fmt.Sprintf("%s header value %q has no name in the body to match", nameHeader, name)
	case name != *want:
		return fmt.Sprintf("%s header value %q does not match body value %q", nameHeader, name, *want)
	}
	return ""
}

func plainHeader(r *http.Request, name string, encoded bool) (string, string) {
	values := r.Header.Values(name)
	if len(values) == 0 {
		return "", "the " + name + " header is missing"
	}
	if len(values) > 1 {
		return "", "the " + name + " header is sent more than once"
	}
	v := values[0]
	for _, c := range []byte(v) {
		if (c < 0x20 || c > 0x7e) && c != '\t' {
			return "", "the " + name + " header holds a character a header value may not"
		}
	}
	inner, ok := strings.CutPrefix(v, "=?base64?")
	if inner, closed := strings.CutSuffix(inner, "?="); encoded && ok && closed {
		b, err := base64.StdEncoding.DecodeString(inner)
		if err != nil {
			return "", "the " + name + " header's base64 value cannot be decoded"
		}
		return string(b), ""
	}
	return v, ""
}
