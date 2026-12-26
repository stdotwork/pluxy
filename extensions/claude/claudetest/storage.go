package claudetest

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
)

type storedFile struct {
	key, id, name, mime string
	data                []byte
	downloadable        bool
}

type storedBatch struct {
	key, id  string
	requests []BatchRequest
	status   string
}

type BatchRequest struct {
	CustomID string          `json:"custom_id"`
	Params   json.RawMessage `json:"params"`
}

func (s *Server) GenerateFile(key, name, mime string, data []byte) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.storeLocked(&storedFile{key: key, name: name, mime: mime, data: data, downloadable: true}).id
}

func (s *Server) BatchRequests(id string) []BatchRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, b := range s.batches {
		if b.id == id {
			return b.requests
		}
	}
	return nil
}

func (s *Server) storeLocked(f *storedFile) *storedFile {
	s.n++
	f.id = fmt.Sprintf("file_011CNha8iCJcU1wXNR6q%04d", s.n)
	s.files = append([]*storedFile{f}, s.files...)
	return f
}

func (f *storedFile) json(beta bool) map[string]any {
	out := map[string]any{"id": f.id, "type": "file", "filename": f.name, "mime_type": f.mime, "size_bytes": len(f.data),
		"created_at": "2026-12-01T00:00:00Z", "downloadable": f.downloadable}
	if !beta {
		out["expires_at"] = nil
	}
	return out
}

func (s *Server) storageKey(w http.ResponseWriter, r *http.Request) string {
	key := r.Header.Get("X-Api-Key")
	if r.Header.Get("Anthropic-Version") == "" {
		apiError(w, http.StatusBadRequest, "invalid_request_error", "anthropic-version: header is required")
		return ""
	}
	if !s.apiKeys[key] {
		apiError(w, http.StatusUnauthorized, "authentication_error", "invalid x-api-key")
		return ""
	}
	return key
}

func reply(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func (s *Server) storedFiles(w http.ResponseWriter, r *http.Request, rest string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := s.storageKey(w, r)
	if key == "" {
		return
	}
	beta := strings.Contains(r.Header.Get("Anthropic-Beta"), "files-api-2025-04-14")
	id, action, _ := strings.Cut(strings.TrimPrefix(rest, "/"), "/")
	switch {
	case id == "" && r.Method == http.MethodPost:
		part, header, err := r.FormFile("file")
		if err != nil {
			apiError(w, http.StatusBadRequest, "invalid_request_error", "file: Field required")
			return
		}
		data, _ := io.ReadAll(part)
		reply(w, s.storeLocked(&storedFile{key: key, name: header.Filename, mime: header.Header.Get("Content-Type"), data: data}).json(beta))
	case id == "" && r.Method == http.MethodGet:
		data := []any{}
		for _, f := range s.files {
			if f.key == key {
				data = append(data, f.json(beta))
			}
		}
		if beta {
			reply(w, map[string]any{"data": data, "has_more": false, "first_id": nil, "last_id": nil})
			return
		}
		reply(w, map[string]any{"data": data, "next_page": nil})
	default:
		f := s.fileLocked(key, id)
		switch {
		case f == nil:
			apiError(w, http.StatusNotFound, "not_found_error", "File `"+id+"` not found.")
		case action == "content" && r.Method == http.MethodGet && !f.downloadable:
			apiError(w, http.StatusBadRequest, "invalid_request_error", "File `"+id+"` is not downloadable.")
		case action == "content" && r.Method == http.MethodGet:
			w.Header().Set("Content-Type", f.mime)
			w.Header().Set("Content-Disposition", `attachment; filename="`+f.name+`"`)
			w.Write(f.data)
		case action == "" && r.Method == http.MethodGet:
			reply(w, f.json(beta))
		case action == "" && r.Method == http.MethodDelete:
			f.key = ""
			reply(w, map[string]any{"id": id, "type": "file_deleted"})
		default:
			apiError(w, http.StatusMethodNotAllowed, "invalid_request_error", "Method Not Allowed")
		}
	}
}

func (s *Server) fileLocked(key, id string) *storedFile {
	for _, f := range s.files {
		if f.id == id && f.key == key {
			return f
		}
	}
	return nil
}

func (s *Server) batchJSON(b *storedBatch) map[string]any {
	n, done := len(b.requests), b.status == "ended"
	counts := map[string]int{"processing": n, "succeeded": 0, "errored": 0, "canceled": 0, "expired": 0}
	out := map[string]any{"id": b.id, "type": "message_batch", "processing_status": b.status, "request_counts": counts,
		"created_at": "2026-12-01T00:00:00Z", "expires_at": "2026-12-02T00:00:00Z", "ended_at": nil, "archived_at": nil,
		"cancel_initiated_at": nil, "results_url": nil}
	if done {
		counts["processing"], counts["succeeded"] = 0, n
		out["ended_at"], out["results_url"] = "2026-12-01T00:10:00Z", s.URL+"/v1/messages/batches/"+b.id+"/results"
	}
	return out
}

func (s *Server) messageBatches(w http.ResponseWriter, r *http.Request, rest string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := s.storageKey(w, r)
	if key == "" {
		return
	}
	id, action, _ := strings.Cut(strings.TrimPrefix(rest, "/"), "/")
	if id == "" {
		if r.Method == http.MethodPost {
			s.createBatch(w, r, key)
			return
		}
		data := []any{}
		for _, b := range s.batches {
			if b.key == key {
				data = append(data, s.batchJSON(b))
			}
		}
		reply(w, map[string]any{"data": data, "has_more": false, "first_id": nil, "last_id": nil})
		return
	}
	var batch *storedBatch
	for _, b := range s.batches {
		if b.id == id && b.key == key {
			batch = b
		}
	}
	switch {
	case batch == nil:
		apiError(w, http.StatusNotFound, "not_found_error", "Could not find message batch with id "+id)
	case action == "" && r.Method == http.MethodGet:
		batch.status = "ended"
		reply(w, s.batchJSON(batch))
	case action == "" && r.Method == http.MethodDelete:
		batch.key = ""
		reply(w, map[string]any{"id": id, "message_batch_id": id, "type": "message_batch_deleted"})
	case action == "cancel" && r.Method == http.MethodPost:
		batch.status = "canceling"
		reply(w, s.batchJSON(batch))
	case action == "results" && r.Method == http.MethodGet && batch.status == "ended":
		w.Header().Set("Content-Type", "application/x-jsonl")
		for _, one := range batch.requests {
			var params struct {
				Model string `json:"model"`
			}
			_ = json.Unmarshal(one.Params, &params)
			_ = json.NewEncoder(w).Encode(map[string]any{"custom_id": one.CustomID, "result": map[string]any{"type": "succeeded", "message": map[string]any{
				"id": "msg_" + one.CustomID, "type": "message", "role": "assistant", "model": params.Model, "stop_reason": "end_turn", "stop_sequence": nil,
				"content": []any{map[string]any{"type": "text", "text": "Hello " + one.CustomID}}, "usage": map[string]int{"input_tokens": 11, "output_tokens": 7}}}})
		}
	default:
		apiError(w, http.StatusBadRequest, "invalid_request_error", "Batch "+id+" has no available results.")
	}
}

func (s *Server) createBatch(w http.ResponseWriter, r *http.Request, key string) {
	body, _ := io.ReadAll(r.Body)
	var in struct {
		Requests []BatchRequest `json:"requests"`
	}
	if json.Unmarshal(body, &in) != nil || len(in.Requests) == 0 {
		apiError(w, http.StatusBadRequest, "invalid_request_error", "requests: Field required")
		return
	}
	if id := s.missingFileLocked(key, body); id != "" {
		apiError(w, http.StatusNotFound, "not_found_error", "File `"+id+"` not found.")
		return
	}
	s.n++
	b := &storedBatch{key: key, id: fmt.Sprintf("msgbatch_01HkcTjaV5uDC8jWR4Zs%04d", s.n), requests: in.Requests, status: "in_progress"}
	s.batches = append([]*storedBatch{b}, s.batches...)
	reply(w, s.batchJSON(b))
}

var namesFile = regexp.MustCompile(`"file_id"\s*:\s*"([^"]+)"`)

func (s *Server) missingFileLocked(key string, body []byte) string {
	for _, m := range namesFile.FindAllSubmatch(body, -1) {
		if s.fileLocked(key, string(m[1])) == nil {
			return string(m[1])
		}
	}
	return ""
}
