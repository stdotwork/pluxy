package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/extensions/antigravity/agtest"
	"github.com/stdotwork/pluxy/extensions/gemini/geminitest"
)

const editToolRequest = `{"model":%q,"max_tokens":64,"stream":true,"messages":[{"role":"user","content":"Hi"}],"tools":[{"name":"Edit","description":"Edit a file",
	"input_schema":{"type":"object","additionalProperties":false,"required":["file_path","new_string"],"properties":{"file_path":{"type":"string"},"new_string":{"type":"string"},"replace_all":{"type":"boolean"}}}}]}`

func messagesToolInput(t *testing.T, base, model string) (input string, pieces int) {
	t.Helper()
	resp := postPath(t, context.Background(), base, "/v1/messages", clientKey, fmt.Sprintf(editToolRequest, model))
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d: %s", resp.StatusCode, b)
	}
	for _, line := range strings.Split(string(b), "\n") {
		var ev struct {
			Delta struct {
				Type    string `json:"type"`
				Partial string `json:"partial_json"`
			} `json:"delta"`
		}
		data, ok := strings.CutPrefix(line, "data: ")
		if ok && json.Unmarshal([]byte(data), &ev) == nil && ev.Delta.Partial != "" {
			input += ev.Delta.Partial
			pieces++
		}
	}
	return input, pieces
}

const wantEditInput = `{"new_string":"one two","file_path":"/a","replace_all":true}`

func TestVertexStreamsToolArguments(t *testing.T) {
	t.Parallel()
	up := geminitest.New(t)
	refuse := false
	up.Generate = func(w http.ResponseWriter, _ *http.Request, req geminitest.Request) {
		asked := strings.Contains(string(req.Body), `"streamFunctionCallArguments":true`)
		if refuse && asked {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"error":{"code":400,"message":"stream_function_call_arguments is not supported by this model.","status":"INVALID_ARGUMENT"}}`)
			return
		}
		parts := []string{`{"functionCall":{"name":"Edit","args":{"new_string":"one two","filePath":"/a","replace_all":"true"}}}`}
		if asked {
			parts = []string{
				`{"functionCall":{"name":"Edit","willContinue":true}}`,
				`{"functionCall":{"partialArgs":[{"jsonPath":"$.new_string","stringValue":"one ","willContinue":true}],"willContinue":true}}`,
				`{"functionCall":{"partialArgs":[{"jsonPath":"$.new_string","stringValue":"two"}],"willContinue":true}}`,
				`{"functionCall":{"partialArgs":[{"jsonPath":"$.filePath","stringValue":"/a"},{"jsonPath":"$.replace_all","stringValue":"true"}],"willContinue":true}}`,
				`{"functionCall":{}}`,
			}
		}
		w.Header().Set("Content-Type", "text/event-stream")
		for _, p := range parts {
			fmt.Fprintf(w, "data: {\"candidates\":[{\"content\":{\"role\":\"model\",\"parts\":[%s]}}]}\n\n", p)
		}
		_, _ = io.WriteString(w, "data: {\"candidates\":[{\"content\":{\"role\":\"model\",\"parts\":[{\"text\":\"\"}]},\"finishReason\":\"STOP\"}]}\n\n")
	}
	base := runCore(t, map[string]any{
		"listen": "127.0.0.1:0", "client_keys": []string{clientKey}, "management_key": managementKeyHash,
		"extension": map[string]any{
			"manifest": filepath.Join(binDir, "gemini", "pluxy-extension.json"),
			"accounts": []any{map[string]any{
				"id": "vertex", "models": []string{"gemini-helium"},
				"settings":   map[string]any{"base_url": up.URL, "vertex": map[string]any{"project": "p", "location": "us-central1"}},
				"credential": map[string]any{"kind": "api_key", "api_key": up.IssueKey()},
			}},
		},
	})
	input, pieces := messagesToolInput(t, base, "gemini-helium")
	var got, want any
	if json.Unmarshal([]byte(input), &got) != nil || json.Unmarshal([]byte(wantEditInput), &want) != nil || fmt.Sprint(got) != fmt.Sprint(want) || pieces < 3 {
		t.Errorf("Claude Code got %s in %d pieces, want %s as it was written", input, pieces, wantEditInput)
	}
	refuse = true
	if input, _ = messagesToolInput(t, base, "gemini-helium"); input != wantEditInput {
		t.Errorf("a model that refuses the field: %s, want %s", input, wantEditInput)
	}
}

func TestAntigravityToolArgumentsFitTheClientsSchema(t *testing.T) {
	t.Parallel()
	srv := agtest.New(t)
	srv.Models = map[string]map[string]any{"gemini-9-preview": {"displayName": "Gemini 9 Preview", "maxTokens": 2000000, "maxOutputTokens": 100000}}
	srv.Generate = func(w http.ResponseWriter, _ *http.Request, _ agtest.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, `data: {"response":{"candidates":[{"content":{"role":"model","parts":[{"functionCall":{"name":"Edit","args":{"new_string":"one two","AbsolutePath":"/a","replace_all":"true","toolSummary":"Editing"}}}]},"finishReason":"STOP"}]}}`+"\n\n")
	}
	base := runCore(t, map[string]any{
		"listen": "127.0.0.1:0", "client_keys": []string{clientKey}, "management_key": managementKeyHash,
		"credentials_dir": filepath.Join(t.TempDir(), "credentials"),
		"extension":       map[string]any{"manifest": filepath.Join(binDir, "antigravity", "pluxy-extension.json"), "accounts": []any{}},
	})
	antigravityLogin(t, base, srv, "ag")
	if input, _ := messagesToolInput(t, base, "gemini-9-preview"); input != wantEditInput {
		t.Errorf("Claude Code got %s, want %s", input, wantEditInput)
	}
}
