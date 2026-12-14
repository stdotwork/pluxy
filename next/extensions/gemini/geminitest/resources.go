package geminitest

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"regexp"
	"strconv"
	"strings"
)

// ResourceCall is one call the fake served on an account-bound resource: its method, its path
// after the API version, and the API key it came with.
type ResourceCall struct {
	Method, Path, Key string
}

type heldResource struct {
	key  string
	body map[string]any
}

type openUpload struct {
	key, mimeType, displayName string
	size                       int64
	data                       []byte
}

// FileURI is the uri Google gives a file in the Files API.
const FileURI = "https://generativelanguage.googleapis.com/v1beta/"

var (
	resourcePath = regexp.MustCompile(`^(.*?)/(v1beta|v1)/((?:cachedContents|files|batches|interactions|operations)(?:/.*)?)$`)
	uploadPath   = regexp.MustCompile(`^(.*?)/upload/(v1beta|v1)/files$`)
	batchPath    = regexp.MustCompile(`^(.*?)/(v1beta|v1)/models/([^/:]+):(batchGenerateContent|asyncBatchEmbedContent)$`)
)

// ResourceCalls lists the resource calls the fake served, oldest first.
//
// The fake serves the Gemini API's account-bound resources in the shapes Google documents
// (https://aistudio.google.com/api-reference/caching.md, files.md, batch-api.md and
// interactions-api.md): cachedContents, files with resumable and multipart uploads, batches
// from :batchGenerateContent and :asyncBatchEmbedContent, and Interactions by id. Each resource
// belongs to the API key that made it. Another key gets 403 PERMISSION_DENIED for a cached
// content or a file and 404 NOT_FOUND for the rest; a generate or countTokens request whose
// cachedContent or fileData.fileUri names another key's resource gets the same 403, and an
// Interactions create whose previous_interaction_id names another key's interaction gets 404.
// Google does not document these refusals' wording; the fake's is the wording users report:
// "CachedContent not found (or permission denied)"
// (https://github.com/langchain-ai/langchain-google/issues/1148), "You do not have permission to
// access the File {id} or it may not exist."
// (https://github.com/google-gemini/deprecated-generative-ai-python/issues/692), and the
// Interactions API's {"error":{"code":"not_found","message":"Requested entity was not found."}}
// (https://github.com/googleapis/python-genai/issues/2985).
func (s *Server) ResourceCalls() []ResourceCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]ResourceCall(nil), s.calls...)
}

func apiKey(r *http.Request) string {
	if k := r.Header.Get("X-Goog-Api-Key"); k != "" {
		return k
	}
	return r.URL.Query().Get("key")
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func (s *Server) serveResource(w http.ResponseWriter, r *http.Request) bool {
	p := r.URL.Path
	var path string
	upload := false
	switch {
	case uploadPath.MatchString(p):
		path, upload = "files", true
	case batchPath.MatchString(p) && r.Method == http.MethodPost:
		m := batchPath.FindStringSubmatch(p)
		path = "models/" + m[3] + ":" + m[4]
	case resourcePath.MatchString(p):
		path = resourcePath.FindStringSubmatch(p)[3]
	default:
		return false
	}
	if !s.validKey(r) && !(upload && r.URL.Query().Has("upload_id")) {
		badKey(w)
		return true
	}
	key := apiKey(r)
	s.mu.Lock()
	s.calls = append(s.calls, ResourceCall{Method: r.Method, Path: path, Key: key})
	s.mu.Unlock()
	body, _ := io.ReadAll(r.Body)
	if upload {
		s.upload(w, r, key, body)
		return true
	}
	if strings.HasPrefix(path, "models/") {
		s.createBatch(w, key, path, body)
		return true
	}
	collection, id, _ := strings.Cut(path, "/")
	if id == "" {
		s.collection(w, r, key, collection, body)
		return true
	}
	s.named(w, r, key, collection, id)
	return true
}

func (s *Server) nextName(prefix string) string {
	s.n++
	return prefix + strconv.Itoa(s.n)
}

func (s *Server) collection(w http.ResponseWriter, r *http.Request, key, collection string, body []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case r.Method == http.MethodGet && collection != "interactions" && collection != "operations":
		member := map[string]string{"cachedContents": "cachedContents", "files": "files", "batches": "operations"}[collection]
		items := []any{}
		for _, name := range s.order {
			if h := s.held[name]; h != nil && h.key == key && strings.HasPrefix(name, collection+"/") {
				items = append(items, h.body)
			}
		}
		writeJSON(w, map[string]any{member: items})
	case r.Method == http.MethodPost && collection == "cachedContents":
		var c map[string]any
		if json.Unmarshal(body, &c) != nil || c == nil || c["model"] == nil {
			googleError(w, http.StatusBadRequest, "INVALID_ARGUMENT", "model is required", "")
			return
		}
		name := s.nextName("cachedContents/c")
		c["name"] = name
		c["expireTime"] = "2026-12-31T00:00:00Z"
		delete(c, "ttl")
		s.keep(name, key, c)
		writeJSON(w, c)
	case r.Method == http.MethodPost && collection == "interactions":
		var c map[string]any
		_ = json.Unmarshal(body, &c)
		if prev, _ := c["previous_interaction_id"].(string); prev != "" {
			if h := s.held["interactions/"+prev]; h == nil || h.key != key {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusNotFound)
				io.WriteString(w, `{"error":{"code":"not_found","message":"Requested entity was not found."}}`)
				return
			}
		}
		name := s.nextName("interactions/i")
		in := map[string]any{"id": strings.TrimPrefix(name, "interactions/"), "model": c["model"], "status": "completed",
			"outputs": []any{map[string]any{"type": "text", "text": "Hello"}}}
		if c["background"] == true {
			in["status"] = "in_progress"
			in["outputs"] = []any{}
		}
		s.keep(name, key, in)
		writeJSON(w, in)
	default:
		http.NotFound(w, r)
	}
}

// Hold gives the resource name, such as files/abc or cachedContents/abc, to the API key, as if
// that key had made it.
func (s *Server) Hold(key, name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.keep(name, key, map[string]any{"name": name})
}

func (s *Server) keep(name, key string, body map[string]any) {
	if s.held == nil {
		s.held = map[string]*heldResource{}
	}
	s.held[name] = &heldResource{key: key, body: body}
	s.order = append(s.order, name)
}

func refuseResource(w http.ResponseWriter, collection, id string) {
	switch collection {
	case "cachedContents":
		googleError(w, http.StatusForbidden, "PERMISSION_DENIED", "CachedContent not found (or permission denied)", "")
	case "files":
		googleError(w, http.StatusForbidden, "PERMISSION_DENIED", fmt.Sprintf("You do not have permission to access the File %s or it may not exist.", id), "")
	default:
		googleError(w, http.StatusNotFound, "NOT_FOUND", "Requested entity was not found.", "")
	}
}

func (s *Server) named(w http.ResponseWriter, r *http.Request, key, collection, id string) {
	action := ""
	if i := strings.IndexAny(id, ":/"); i >= 0 {
		id, action = id[:i], id[i+1:]
	}
	name := collection + "/" + id
	s.mu.Lock()
	h := s.held[name]
	s.mu.Unlock()
	if h == nil || h.key != key {
		refuseResource(w, collection, id)
		return
	}
	switch {
	case r.Method == http.MethodGet && collection == "interactions" && r.URL.Query().Get("stream") == "true":
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "event: interaction.start\ndata: {\"event_type\":\"interaction.start\",\"interaction\":{\"id\":%q}}\n\n", id)
		io.WriteString(w, "event: content.delta\ndata: {\"event_type\":\"content.delta\",\"delta\":{\"type\":\"text\",\"text\":\"Hello\"}}\n\n")
		io.WriteString(w, "event: interaction.complete\ndata: {\"event_type\":\"interaction.complete\"}\n\n")
	case r.Method == http.MethodGet && collection == "files" && action == "download" && r.URL.Query().Get("alt") == "media":
		s.mu.Lock()
		defer s.mu.Unlock()
		mime, _ := h.body["mimeType"].(string)
		w.Header().Set("Content-Type", mime)
		_, _ = w.Write(s.bytes[name])
	case r.Method == http.MethodGet && action == "":
		s.mu.Lock()
		defer s.mu.Unlock()
		writeJSON(w, h.body)
	case r.Method == http.MethodPatch && collection == "cachedContents" && action == "":
		s.mu.Lock()
		defer s.mu.Unlock()
		h.body["expireTime"] = "2027-01-31T00:00:00Z"
		writeJSON(w, h.body)
	case r.Method == http.MethodDelete && action == "":
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.held, name)
		writeJSON(w, map[string]any{})
	case r.Method == http.MethodPost && (collection == "batches" && action == "cancel" || collection == "interactions" && action == "cancel"):
		s.mu.Lock()
		defer s.mu.Unlock()
		if collection == "interactions" {
			h.body["status"] = "cancelled"
			writeJSON(w, h.body)
			return
		}
		writeJSON(w, map[string]any{})
	default:
		http.NotFound(w, r)
	}
}

func (s *Server) createBatch(w http.ResponseWriter, key, path string, body []byte) {
	model, method, _ := strings.Cut(strings.TrimPrefix(path, "models/"), ":")
	var b map[string]any
	if json.Unmarshal(body, &b) != nil || b["batch"] == nil {
		googleError(w, http.StatusBadRequest, "INVALID_ARGUMENT", "batch is required", "")
		return
	}
	kind := "GenerateContentBatch"
	if method == "asyncBatchEmbedContent" {
		kind = "EmbedContentBatch"
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	name := s.nextName("batches/b")
	op := map[string]any{"name": name, "metadata": map[string]any{
		"@type": "type.googleapis.com/google.ai.generativelanguage.v1main." + kind,
		"name":  name, "model": "models/" + model, "state": "BATCH_STATE_PENDING"}}
	s.keep(name, key, op)
	writeJSON(w, op)
}

func (s *Server) upload(w http.ResponseWriter, r *http.Request, key string, body []byte) {
	if r.Method != http.MethodPost {
		http.NotFound(w, r)
		return
	}
	if id := r.URL.Query().Get("upload_id"); id != "" {
		s.chunk(w, r, id, body)
		return
	}
	switch strings.ToLower(r.Header.Get("X-Goog-Upload-Protocol")) {
	case "resumable":
		if !strings.EqualFold(r.Header.Get("X-Goog-Upload-Command"), "start") {
			googleError(w, http.StatusBadRequest, "INVALID_ARGUMENT", "a resumable upload starts with the start command", "")
			return
		}
		var meta struct {
			File struct {
				DisplayName string `json:"displayName"`
			} `json:"file"`
		}
		_ = json.Unmarshal(body, &meta)
		size, _ := strconv.ParseInt(r.Header.Get("X-Goog-Upload-Header-Content-Length"), 10, 64)
		s.mu.Lock()
		if s.uploads == nil {
			s.uploads = map[string]*openUpload{}
		}
		id := s.nextName("u")
		s.uploads[id] = &openUpload{key: key, mimeType: r.Header.Get("X-Goog-Upload-Header-Content-Type"), displayName: meta.File.DisplayName, size: size}
		s.mu.Unlock()
		prefix := uploadPath.FindStringSubmatch(r.URL.Path)
		w.Header().Set("X-Goog-Upload-URL", s.URL+prefix[1]+"/upload/"+prefix[2]+"/files?upload_id="+id+"&upload_protocol=resumable")
		w.Header().Set("X-Goog-Upload-Status", "active")
	case "multipart":
		_, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || params["boundary"] == "" {
			googleError(w, http.StatusBadRequest, "INVALID_ARGUMENT", "a multipart upload needs a multipart/related body", "")
			return
		}
		mr := multipart.NewReader(bytes.NewReader(body), params["boundary"])
		var meta struct {
			File struct {
				DisplayName string `json:"displayName"`
			} `json:"file"`
		}
		up := &openUpload{key: key}
		for i := 0; ; i++ {
			part, err := mr.NextPart()
			if err != nil {
				break
			}
			data, _ := io.ReadAll(part)
			if i == 0 {
				_ = json.Unmarshal(data, &meta)
				continue
			}
			up.mimeType, up.data = part.Header.Get("Content-Type"), data
		}
		up.displayName, up.size = meta.File.DisplayName, int64(len(up.data))
		s.mu.Lock()
		f := s.finish(up)
		s.mu.Unlock()
		w.Header().Set("X-Goog-Upload-Status", "final")
		writeJSON(w, map[string]any{"file": f})
	default:
		googleError(w, http.StatusBadRequest, "INVALID_ARGUMENT", "unknown upload protocol", "")
	}
}

func (s *Server) chunk(w http.ResponseWriter, r *http.Request, id string, body []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	up := s.uploads[id]
	if up == nil {
		googleError(w, http.StatusNotFound, "NOT_FOUND", "upload not found", "")
		return
	}
	if k := apiKey(r); k != "" && k != up.key {
		googleError(w, http.StatusForbidden, "PERMISSION_DENIED", "the upload belongs to another key", "")
		return
	}
	cmd := strings.ToLower(r.Header.Get("X-Goog-Upload-Command"))
	if off, err := strconv.ParseInt(r.Header.Get("X-Goog-Upload-Offset"), 10, 64); err != nil || off != int64(len(up.data)) {
		googleError(w, http.StatusBadRequest, "INVALID_ARGUMENT", "the offset does not match the bytes received", "")
		return
	}
	up.data = append(up.data, body...)
	if !strings.Contains(cmd, "finalize") {
		w.Header().Set("X-Goog-Upload-Status", "active")
		return
	}
	delete(s.uploads, id)
	f := s.finish(up)
	w.Header().Set("X-Goog-Upload-Status", "final")
	writeJSON(w, map[string]any{"file": f})
}

func (s *Server) finish(up *openUpload) map[string]any {
	name := s.nextName("files/f")
	f := map[string]any{"name": name, "displayName": up.displayName, "mimeType": up.mimeType,
		"sizeBytes": strconv.Itoa(len(up.data)), "uri": FileURI + name, "state": "ACTIVE"}
	s.keep(name, up.key, f)
	if s.bytes == nil {
		s.bytes = map[string][]byte{}
	}
	s.bytes[name] = up.data
	return f
}

// UploadedBytes returns the bytes of the file the fake holds under name.
func (s *Server) UploadedBytes(name string) []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.bytes[name]
}

type usingRequest struct {
	CachedContent string `json:"cachedContent"`
	Contents      []struct {
		Parts []struct {
			FileData *struct {
				FileURI string `json:"fileUri"`
			} `json:"fileData"`
		} `json:"parts"`
	} `json:"contents"`
	Inner *usingRequest `json:"generateContentRequest"`
}

func (s *Server) refusedResource(w http.ResponseWriter, key string, body []byte) bool {
	var req usingRequest
	if json.Unmarshal(body, &req) != nil {
		return false
	}
	if req.Inner != nil {
		req = *req.Inner
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if c := req.CachedContent; c != "" {
		if h := s.held[c]; h == nil || h.key != key {
			refuseResource(w, "cachedContents", strings.TrimPrefix(c, "cachedContents/"))
			return true
		}
	}
	for _, c := range req.Contents {
		for _, p := range c.Parts {
			if p.FileData == nil {
				continue
			}
			name, ok := strings.CutPrefix(p.FileData.FileURI, FileURI)
			if !ok && strings.HasPrefix(p.FileData.FileURI, "files/") {
				name, ok = p.FileData.FileURI, true
			}
			if !ok {
				continue
			}
			if h := s.held[name]; h == nil || h.key != key {
				refuseResource(w, "files", strings.TrimPrefix(name, "files/"))
				return true
			}
		}
	}
	return false
}
