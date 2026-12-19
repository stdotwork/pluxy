package e2e

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
)

func TestOpenAICompatibleModelListCarriesUpstreamMetadata(t *testing.T) {
	t.Parallel()
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			http.NotFound(w, r)
			return
		}
		io.WriteString(w, `{"data":[{"id":"vendor/sonnet","name":"Vendor: Sonnet","context_length":200000,
			"architecture":{"input_modalities":["text","image","file"],"output_modalities":["text"]},
			"top_provider":{"context_length":200000,"max_completion_tokens":64000},
			"supported_parameters":["tools","structured_outputs","reasoning"]}]}`)
	}))
	t.Cleanup(up.Close)
	base := runCore(t, map[string]any{
		"listen":         "127.0.0.1:0",
		"client_keys":    []string{clientKey},
		"management_key": managementKeyHash,
		"extension": map[string]any{
			"manifest": filepath.Join(binDir, "pluxy-extension.json"),
			"accounts": []any{map[string]any{
				"id":         "up",
				"settings":   map[string]any{"base_url": up.URL + "/v1"},
				"credential": map[string]any{"kind": "api_key", "api_key": upstreamKey},
			}},
		},
	})
	get := func(path string, header map[string]string) map[string]any {
		t.Helper()
		req, _ := http.NewRequest(http.MethodGet, base+path, nil)
		req.Header.Set("Authorization", "Bearer "+clientKey)
		for k, v := range header {
			req.Header.Set(k, v)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out map[string]any
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s: %d, %v", path, resp.StatusCode, err)
		}
		return out
	}
	first := func(out map[string]any, key string) map[string]any {
		t.Helper()
		list, _ := out[key].([]any)
		if len(list) != 1 {
			t.Fatalf("%s = %v, want one model", key, out[key])
		}
		return list[0].(map[string]any)
	}

	openai := first(get("/v1/models", nil), "data")
	caps, _ := openai["capabilities"].(map[string]any)
	if openai["context_length"] != 200000.0 || openai["max_output_tokens"] != 64000.0 ||
		caps["tools"] != true || caps["vision"] != true || caps["pdf"] != true || caps["reasoning"] != true || caps["structured_output"] != true {
		t.Errorf("OpenAI list model = %v", openai)
	}
	anthropic := first(get("/v1/models", map[string]string{"Anthropic-Version": "2023-06-01"}), "data")
	if anthropic["max_input_tokens"] != 200000.0 || anthropic["max_tokens"] != 64000.0 {
		t.Errorf("Anthropic list model = %v", anthropic)
	}
	gemini := first(get("/v1beta/models", nil), "models")
	if gemini["inputTokenLimit"] != 200000.0 || gemini["outputTokenLimit"] != 64000.0 {
		t.Errorf("Gemini list model = %v", gemini)
	}
	if in, _ := gemini["supportedInputModalities"].([]any); len(in) != 3 || in[1] != "image" {
		t.Errorf("Gemini list input modalities = %v", gemini["supportedInputModalities"])
	}
}
