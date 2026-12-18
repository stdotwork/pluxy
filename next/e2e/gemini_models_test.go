package e2e

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	mgmt "github.com/stdotwork/pluxy/next/management"
)

func TestGeminiAPIKeyServesItsPulledModels(t *testing.T) {
	t.Parallel()
	const generated = `{"candidates":[{"content":{"role":"model","parts":[{"text":"hi"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":1,"candidatesTokenCount":1,"totalTokenCount":2}}`
	up := newFakeGemini(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1beta/models":
			io.WriteString(w, `{"models":[
				{"name":"models/aqa","supportedGenerationMethods":["generateAnswer"]},
				{"name":"models/gemini-pulled-chat","supportedGenerationMethods":["generateContent","countTokens"]},
				{"name":"models/gemini-pulled-embedding","supportedGenerationMethods":["embedContent"]}]}`)
		case "/v1beta/models/gemini-pulled-embedding:embedContent":
			io.WriteString(w, `{"embedding":{"values":[0.25,0.5]},"usageMetadata":{"promptTokenCount":3}}`)
		case "/v1beta/models/gemini-pulled-chat:generateContent":
			io.WriteString(w, generated)
		default:
			w.WriteHeader(http.StatusNotFound)
			io.WriteString(w, `{"error":{"code":404,"message":"models/gemini-pulled-embedding is not found for API version v1beta, or is not supported for generateContent.","status":"NOT_FOUND"}}`)
		}
	})
	base := runCore(t, map[string]any{
		"listen":         "127.0.0.1:0",
		"client_keys":    []string{clientKey},
		"management_key": managementKeyHash,
		"extension": map[string]any{
			"manifest": geminiManifest(t),
			"accounts": []any{map[string]any{
				"id":         "gemini-pulled",
				"settings":   map[string]any{"base_url": up.URL},
				"credential": map[string]any{"kind": "api_key", "api_key": "fake-gemini-key"},
			}},
		},
	})

	call := func(t *testing.T, method, path, body string) (int, string) {
		t.Helper()
		req, err := http.NewRequestWithContext(context.Background(), method, base+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Goog-Api-Key", clientKey)
		req.Header.Set("Authorization", "Bearer "+clientKey)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(raw)
	}
	embed := func(t *testing.T) {
		t.Helper()
		code, body := call(t, http.MethodPost, "/v1/embeddings", `{"model":"gemini-pulled-embedding","input":"hello"}`)
		if code != http.StatusOK || !strings.Contains(body, "[0.25,0.5]") {
			t.Fatalf("embeddings: status %d: %s", code, body)
		}
	}

	embed(t)

	code, body := call(t, http.MethodGet, "/v1beta/models", "")
	var list struct {
		Models []struct {
			Name    string   `json:"name"`
			Methods []string `json:"supportedGenerationMethods"`
		} `json:"models"`
	}
	if err := json.Unmarshal([]byte(body), &list); code != http.StatusOK || err != nil {
		t.Fatalf("list: status %d: %s", code, body)
	}
	methods := map[string]string{}
	for _, m := range list.Models {
		methods[m.Name] = strings.Join(m.Methods, ",")
	}
	if methods["models/gemini-pulled-embedding"] != "embedContent" || methods["models/aqa"] != "generateAnswer" {
		t.Errorf("listed methods = %v", methods)
	}

	status, raw := managedJSON(t, base, managementKey, http.MethodGet, "/setup/clients/codex/paste", nil)
	var paste mgmt.ClientPaste
	if status != http.StatusOK || json.Unmarshal(raw, &paste) != nil || paste.Model != "gemini-pulled-chat" || !slices.Equal(paste.Models, []string{"gemini-pulled-chat"}) {
		t.Errorf("suggested tool model: status %d: %s", status, raw)
	}

	if code, body := call(t, http.MethodPost, "/v1beta/models/gemini-pulled-embedding:generateContent",
		`{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`); code != http.StatusNotFound {
		t.Fatalf("generateContent on an embedding model: status %d: %s", code, body)
	}
	embed(t)
}
