package e2e

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/extensions/claude/claudetest"
)

func claudeAPI(t *testing.T, method, url, contentType, body string, headers ...string) (int, string, http.Header) {
	t.Helper()
	req, err := http.NewRequest(method, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Api-Key", clientKey)
	req.Header.Set("Anthropic-Version", "2026-10-21")
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b), resp.Header
}

func claudeUpload(t *testing.T, base, name string) string {
	t.Helper()
	var form bytes.Buffer
	w := multipart.NewWriter(&form)
	part, _ := w.CreateFormFile("file", name)
	_, _ = io.WriteString(part, "hello")
	w.Close()
	status, body, _ := claudeAPI(t, "POST", base+"/v1/files", w.FormDataContentType(), form.String())
	var made struct{ ID string }
	if json.Unmarshal([]byte(body), &made) != nil || status != 200 || made.ID == "" {
		t.Fatalf("upload: %d %s", status, body)
	}
	return made.ID
}

func TestClaudeFilesAndBatches(t *testing.T) {
	t.Parallel()
	srv := claudetest.New(t)
	keys := []string{srv.IssueKey(), srv.IssueKey()}
	account := func(id, key string) map[string]any {
		return map[string]any{"id": id, "settings": srv.Settings(""), "credential": map[string]any{"kind": "api_key", "api_key": key},
			"models": []any{map[string]any{"name": "claude-opus-5-6", "alias": "best"}, "claude-haiku-5-5"}}
	}
	subscription := account("sub", srv.SetupToken())
	subscription["priority"] = 10
	base := runCore(t, map[string]any{
		"listen": "127.0.0.1:0", "client_keys": []string{clientKey}, "management_key": managementKeyHash,
		"extension": map[string]any{
			"manifest": filepath.Join(binDir, "claude", "pluxy-extension.json"),
			"accounts": []any{subscription, account("one", keys[0]), account("two", keys[1])},
		},
	})

	for range 3 {
		id := claudeUpload(t, base, "notes.txt")
		if status, body, _ := claudeAPI(t, "GET", base+"/v1/files", "", ""); status != 200 || !strings.Contains(body, id) {
			t.Fatalf("the list after an upload: %d %s, want %s in it", status, body, id)
		}
		for range 2 {
			ask := `{"model":"claude-haiku-5-5","max_tokens":16,"messages":[{"role":"user","content":[{"type":"document","source":{"type":"file","file_id":"` + id + `"}}]}]}`
			if status, body, _ := claudeAPI(t, "POST", base+"/v1/messages", "application/json", ask); status != 200 {
				t.Fatalf("a message with %s: %d %s", id, status, body)
			}
			if status, body, _ := claudeAPI(t, "GET", base+"/v1/files/"+id, "", ""); status != 200 || !strings.Contains(body, `"expires_at"`) {
				t.Fatalf("metadata: %d %s", status, body)
			}
		}
		if status, body, _ := claudeAPI(t, "GET", base+"/v1/files/"+id+"/content", "", ""); status != 400 || !strings.Contains(body, "not downloadable") {
			t.Fatalf("downloading an upload: %d %s", status, body)
		}
		if status, body, _ := claudeAPI(t, "DELETE", base+"/v1/files/"+id, "", ""); status != 200 || !strings.Contains(body, "file_deleted") {
			t.Fatalf("delete: %d %s", status, body)
		}
		if status, body, _ := claudeAPI(t, "GET", base+"/v1/files/"+id, "", ""); status != 404 || !strings.Contains(body, "not_found_error") || !strings.Contains(body, id) {
			t.Fatalf("a deleted file: %d %s", status, body)
		}
	}

	picture := string([]byte{0x89, 'P', 'N', 'G', 0, 0xff, 0xfe})
	unseen := srv.GenerateFile(keys[1], "chart.png", "image/png", []byte(picture))
	status, body, header := claudeAPI(t, "GET", base+"/v1/files/"+unseen+"/content", "", "")
	if status != 200 || body != picture || !strings.EqualFold(header.Get("Content-Type"), "image/png") || !strings.Contains(header.Get("Content-Disposition"), "chart.png") {
		t.Fatalf("a file Claude made on the second account: %d %q %v", status, body, header)
	}
	unseen = srv.GenerateFile(keys[1], "a.txt", "text/plain", []byte("a"))
	ask := `{"model":"claude-haiku-5-5","max_tokens":16,"messages":[{"role":"user","content":[{"type":"container_upload","file_id":"` + unseen + `"}]}]}`
	if status, body, _ := claudeAPI(t, "POST", base+"/v1/messages", "application/json", ask); status != 200 {
		t.Fatalf("a message with a file pluxy has not seen: %d %s", status, body)
	}

	if status, body, _ = claudeAPI(t, "GET", base+"/v1/files", "", "", "Anthropic-Beta", "files-api-2025-04-14"); status != 200 || !strings.Contains(body, `"has_more"`) {
		t.Fatalf("list with the beta: %d %s", status, body)
	}

	batch := `{"requests":[{"custom_id":"a","params":{"model":"best","max_tokens":8,"messages":[]}},{"custom_id":"b","params":{"model":"best","max_tokens":8,"messages":[]}}]}`
	status, body, _ = claudeAPI(t, "POST", base+"/v1/messages/batches", "application/json", batch)
	var made struct {
		ID         string
		ResultsURL *string `json:"results_url"`
	}
	if json.Unmarshal([]byte(body), &made) != nil || status != 200 || made.ResultsURL != nil {
		t.Fatalf("create batch: %d %s", status, body)
	}
	for _, r := range srv.BatchRequests(made.ID) {
		if !strings.Contains(string(r.Params), `"model":"claude-opus-5-6"`) {
			t.Errorf("the batch went out with %s, want the account's name for the model", r.Params)
		}
	}
	status, body, _ = claudeAPI(t, "GET", base+"/v1/messages/batches/"+made.ID, "", "")
	if want := base + "/v1/messages/batches/" + made.ID + "/results"; json.Unmarshal([]byte(body), &made) != nil || status != 200 || made.ResultsURL == nil || *made.ResultsURL != want {
		t.Fatalf("batch: %d %s, want its results at %s", status, body, want)
	}
	if status, body, _ = claudeAPI(t, "GET", *made.ResultsURL, "", ""); status != 200 || strings.Count(body, "\n") != 2 || !strings.Contains(body, "Hello b") {
		t.Fatalf("results: %d %s", status, body)
	}
	if status, body, _ = claudeAPI(t, "DELETE", base+"/v1/messages/batches/"+made.ID, "", ""); status != 200 {
		t.Fatalf("delete batch: %d %s", status, body)
	}
}

func TestClaudeFilesNeedAnAPIKey(t *testing.T) {
	t.Parallel()
	srv := claudetest.New(t)
	base := runCore(t, map[string]any{
		"listen": "127.0.0.1:0", "client_keys": []string{clientKey}, "management_key": managementKeyHash,
		"extension": map[string]any{
			"manifest": filepath.Join(binDir, "claude", "pluxy-extension.json"),
			"accounts": []any{map[string]any{"id": "sub", "settings": srv.Settings(""), "models": []string{"claude-haiku-5-5"},
				"credential": map[string]any{"kind": "api_key", "api_key": srv.SetupToken()}}},
		},
	})
	for _, path := range []string{"/v1/files", "/v1/files/file_x", "/v1/messages/batches"} {
		status, body, _ := claudeAPI(t, "GET", base+path, "", "")
		if status != 404 || !strings.Contains(body, "Add an API key account in pluxy") || !strings.Contains(body, `"type":"error"`) {
			t.Errorf("GET %s with only a subscription: %d %s", path, status, body)
		}
	}
	ask := `{"model":"claude-haiku-5-5","max_tokens":16,"messages":[{"role":"user","content":[{"type":"container_upload","file_id":"file_x"}]}]}`
	if status, body, _ := claudeAPI(t, "POST", base+"/v1/messages", "application/json", ask); status != 404 || !strings.Contains(body, "send the file in the request") {
		t.Errorf("a message naming a file, with only a subscription: %d %s", status, body)
	}
	if n := len(srv.Requests()); n != 0 {
		t.Errorf("the subscription was asked %d times", n)
	}
}
