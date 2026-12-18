package e2e

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	mgmt "github.com/stdotwork/pluxy/next/management"
)

type fakeOpenAIResources struct {
	mu    sync.Mutex
	n     int
	owner map[string]string
	seen  []string
}

func (f *fakeOpenAIResources) take() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := f.seen
	f.seen = nil
	return out
}

var openAIFileContent = []byte("{\"custom_id\":\"1\"}\n\x00\x01\xfe\xff")

func (f *fakeOpenAIResources) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	body, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	defer f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	if r.Method == http.MethodGet && r.URL.Path == "/v1/models" {
		_, _ = io.WriteString(w, `{"object":"list","data":[{"id":"gpt-test","object":"model"}]}`)
		return
	}
	f.seen = append(f.seen, key+" "+r.Method+" "+r.URL.Path)
	notFound := func(id string) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = fmt.Fprintf(w, `{"error":{"message":"No such File object: %s","type":"invalid_request_error","param":"id","code":null}}`, id)
	}
	made := func(prefix string) string {
		f.n++
		id := fmt.Sprintf("%s%d", prefix, f.n)
		f.owner[id] = key
		return id
	}
	segments := strings.Split(strings.TrimPrefix(r.URL.Path, "/v1/"), "/")
	if len(segments) > 1 && segments[0] != "chat" && f.owner[segments[1]] != key {
		notFound(segments[1])
		return
	}
	switch op := r.Method + " " + segments[0]; {
	case op == "POST chat":
		var req struct {
			Messages []struct {
				Content json.RawMessage `json:"content"`
			} `json:"messages"`
		}
		_ = json.Unmarshal(body, &req)
		var parts []struct {
			File struct {
				FileID string `json:"file_id"`
			} `json:"file"`
		}
		_ = json.Unmarshal(req.Messages[0].Content, &parts)
		for _, p := range parts {
			if p.File.FileID != "" && f.owner[p.File.FileID] != key {
				notFound(p.File.FileID)
				return
			}
		}
		_, _ = io.WriteString(w, `{"id":"chatcmpl_1","object":"chat.completion","created":1700000000,"model":"gpt-test",`+
			`"choices":[{"index":0,"message":{"role":"assistant","content":"read"},"finish_reason":"stop"}],`+
			`"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`)
	case op == "POST files":
		if !bytes.Contains(body, openAIFileContent) || !strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data; boundary=") {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"error":{"message":"the upload did not arrive whole","type":"invalid_request_error"}}`)
			return
		}
		_, _ = fmt.Fprintf(w, `{"id":%q,"object":"file","purpose":"batch"}`, made("file-"))
	case op == "GET files" && len(segments) == 3:
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(openAIFileContent)
	case op == "GET files" && len(segments) == 2:
		_, _ = fmt.Fprintf(w, `{"id":%q,"object":"file"}`, segments[1])
	case op == "DELETE files":
		delete(f.owner, segments[1])
		_, _ = fmt.Fprintf(w, `{"id":%q,"object":"file","deleted":true}`, segments[1])
	case op == "POST batches" && len(segments) == 1:
		var req struct {
			InputFileID string `json:"input_file_id"`
		}
		_ = json.Unmarshal(body, &req)
		if f.owner[req.InputFileID] != key {
			notFound(req.InputFileID)
			return
		}
		_, _ = fmt.Fprintf(w, `{"id":%q,"object":"batch","input_file_id":%q,"status":"validating"}`, made("batch_"), req.InputFileID)
	case op == "GET batches" && len(segments) == 2:
		out := "file-out-" + segments[1]
		f.owner[out] = key
		_, _ = fmt.Fprintf(w, `{"id":%q,"object":"batch","status":"completed","output_file_id":%q}`, segments[1], out)
	default:
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"detail":"Not Found"}`)
	}
}

func resourceCall(t *testing.T, base, method, path, contentType string, body []byte, pin string) (int, http.Header, []byte) {
	t.Helper()
	req, err := http.NewRequest(method, base+path, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+clientKey)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if pin != "" {
		req.Header.Set("X-Pluxy-Account", pin)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	reply, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header, reply
}

func TestOpenAIResourcesStayOnTheirAccount(t *testing.T) {
	t.Parallel()
	fake := &fakeOpenAIResources{owner: map[string]string{}}
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)
	keys := map[string]string{"one": "made-up-resources-one", "two": "made-up-resources-two"}
	var accounts []any
	for _, id := range []string{"one", "two"} {
		accounts = append(accounts, map[string]any{"id": id, "models": []string{"gpt-test"}, "priority": map[string]int{"one": 10, "two": 0}[id],
			"settings":   map[string]any{"base_url": srv.URL + "/v1", "wire_api": "chat"},
			"credential": map[string]any{"kind": "api_key", "api_key": keys[id]}})
	}
	cfg := map[string]any{
		"listen":         "127.0.0.1:0",
		"client_keys":    []string{clientKey},
		"management_key": managementKeyHash,
		"extension":      map[string]any{"manifest": filepath.Join(binDir, "pluxy-extension.json"), "accounts": accounts},
	}
	base := runCore(t, cfg)
	onlyTwo := func(what string, want ...string) {
		t.Helper()
		got := fake.take()
		if len(got) != len(want) {
			t.Fatalf("%s: upstream got %v, want %v", what, got, want)
		}
		for i := range want {
			if got[i] != keys["two"]+" "+want[i] {
				t.Fatalf("%s: upstream got %v, want %v on account two's key", what, got, want)
			}
		}
	}

	var form bytes.Buffer
	mw := multipart.NewWriter(&form)
	_ = mw.WriteField("purpose", "batch")
	part, _ := mw.CreateFormFile("file", "in.jsonl")
	_, _ = part.Write(openAIFileContent)
	_ = mw.Close()
	status, header, body := resourceCall(t, base, http.MethodPost, "/v1/files", mw.FormDataContentType(), form.Bytes(), "two")
	var file struct {
		ID string `json:"id"`
	}
	if status != http.StatusOK || json.Unmarshal(body, &file) != nil || file.ID == "" {
		t.Fatalf("upload: %d %s", status, body)
	}
	maker := header.Get("X-Pluxy-Account")
	onlyTwo("upload", "POST /v1/files")

	for range 2 {
		status, header, body = resourceCall(t, base, http.MethodGet, "/v1/files/"+file.ID, "", nil, "")
		if status != http.StatusOK || header.Get("X-Pluxy-Account") != maker {
			t.Fatalf("retrieve: %d from %q: %s", status, header.Get("X-Pluxy-Account"), body)
		}
		onlyTwo("retrieve", "GET /v1/files/"+file.ID)
	}
	status, header, body = resourceCall(t, base, http.MethodGet, "/v1/files/"+file.ID+"/content", "", nil, "")
	if status != http.StatusOK || header.Get("Content-Type") != "application/octet-stream" || !bytes.Equal(body, openAIFileContent) {
		t.Fatalf("content: %d %q %q", status, header.Get("Content-Type"), body)
	}
	onlyTwo("content", "GET /v1/files/"+file.ID+"/content")

	status, _, body = resourceCall(t, base, http.MethodPost, "/v1/batches", "application/json",
		[]byte(`{"input_file_id":"`+file.ID+`","endpoint":"/v1/chat/completions","completion_window":"24h"}`), "")
	var batch struct {
		ID string `json:"id"`
	}
	if status != http.StatusOK || json.Unmarshal(body, &batch) != nil || batch.ID == "" {
		t.Fatalf("batch: %d %s", status, body)
	}
	onlyTwo("batch create", "POST /v1/batches")
	if status, _, body = resourceCall(t, base, http.MethodGet, "/v1/batches/"+batch.ID, "", nil, ""); status != http.StatusOK {
		t.Fatalf("batch retrieve: %d %s", status, body)
	}
	onlyTwo("batch retrieve", "GET /v1/batches/"+batch.ID)
	if status, _, body = resourceCall(t, base, http.MethodGet, "/v1/files/file-out-"+batch.ID+"/content", "", nil, ""); status != http.StatusOK {
		t.Fatalf("batch output: %d %s", status, body)
	}
	onlyTwo("batch output", "GET /v1/files/file-out-"+batch.ID+"/content")

	chat := `{"model":"gpt-test","messages":[{"role":"user","content":[{"type":"text","text":"read"},{"type":"file","file":{"file_id":"` + file.ID + `"}}]}]}`
	if code, reply := clientPost(t, base, "/v1/chat/completions", chat, nil); code != http.StatusOK {
		t.Fatalf("chat with the file: %d %s", code, reply)
	}
	onlyTwo("chat with the file", "POST /v1/chat/completions")

	status, _, body = resourceCall(t, base, http.MethodGet, "/v1/files/file-nowhere", "", nil, "")
	var missing struct {
		Error struct {
			Message string `json:"message"`
			Type    string `json:"type"`
		} `json:"error"`
	}
	if status != http.StatusNotFound || json.Unmarshal(body, &missing) != nil || missing.Error.Message != "No such File object: file-nowhere" || missing.Error.Type != "invalid_request_error" {
		t.Fatalf("unknown file: %d %s", status, body)
	}
	if got := fake.take(); len(got) != 2 {
		t.Fatalf("unknown file asked %v, want both accounts", got)
	}

	fresh := runCore(t, cfg)
	status, _, body = resourceCall(t, fresh, http.MethodGet, "/v1/files/"+file.ID, "", nil, "")
	if got := fake.take(); status != http.StatusOK || len(got) != 2 || !strings.HasPrefix(got[0], keys["one"]+" ") || !strings.HasPrefix(got[1], keys["two"]+" ") {
		t.Fatalf("a file a fresh core does not know: %d %s after %v", status, body, got)
	}
	if code, reply := clientPost(t, fresh, "/v1/chat/completions", chat, nil); code != http.StatusOK {
		t.Fatalf("chat on the fresh core: %d %s", code, reply)
	}
	onlyTwo("chat on the fresh core, pinned by the file it found", "POST /v1/chat/completions")

	cold := runCore(t, cfg)
	if code, reply := clientPost(t, cold, "/v1/chat/completions", chat, nil); code != http.StatusOK {
		t.Fatalf("chat naming a file a fresh core does not know: %d %s", code, reply)
	}
	if got := fake.take(); len(got) != 2 || got[0] != keys["one"]+" POST /v1/chat/completions" || got[1] != keys["two"]+" POST /v1/chat/completions" {
		t.Fatalf("chat naming a file a fresh core does not know went to %v, want one, then two", got)
	}
	for _, core := range []string{fresh, cold} {
		var list mgmt.AccountsReply
		if code := manage(t, core, http.MethodGet, "/accounts", nil, &list); code != http.StatusOK || len(list.Accounts) != 2 {
			t.Fatalf("account list: %d %+v", code, list)
		}
		for _, a := range list.Accounts {
			if a.Health.State != mgmt.HealthOK || a.CooldownUntil != nil {
				t.Errorf("after the fallback, account %s is %+v (cooldown until %v)", a.ID, a.Health, a.CooldownUntil)
			}
		}
	}

	if status, _, body = resourceCall(t, fresh, http.MethodDelete, "/v1/files/"+file.ID, "", nil, ""); status != http.StatusOK {
		t.Fatalf("delete: %d %s", status, body)
	}
	onlyTwo("delete", "DELETE /v1/files/"+file.ID)
	if status, _, _ = resourceCall(t, fresh, http.MethodGet, "/v1/files/"+file.ID, "", nil, ""); status != http.StatusNotFound {
		t.Fatalf("a deleted file: %d", status)
	}
	if got := fake.take(); len(got) != 2 {
		t.Fatalf("a deleted file asked %v, want both accounts", got)
	}
}
